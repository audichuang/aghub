package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

const userAgent = "aghub-plugin-installer"

// httpClient must not decompress: the body is a .tar.gz we decompress
// ourselves, even when a host also labels it Content-Encoding: gzip.
func httpClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	transport.Proxy = git.Proxy
	return &http.Client{Transport: transport, Timeout: timeout}
}

func get(client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return client.Do(req)
}

// downloadAndExtract returns the commit of what it unpacked into target.
func downloadAndExtract(client *http.Client, url, target string) (string, error) {
	response, err := get(client, url)
	if err != nil {
		return "", wrap(err, "Failed to download tarball")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return "", fmt.Errorf("Failed to download: HTTP %s", response.Status)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return "", wrap(err, "Failed to read response body")
	}
	commit, err := extractTarball(data, target)
	if err != nil {
		return "", fmt.Errorf("Failed to extract tarball from %s: %s", url, err)
	}
	return commit, nil
}

// safeArchivePath normalizes an entry name, rejecting absolute paths and "..".
func safeArchivePath(name string) (string, error) {
	slashed := filepath.ToSlash(name)
	if name == "" || strings.HasPrefix(slashed, "/") || filepath.VolumeName(name) != "" {
		return "", fmt.Errorf("Unsafe archive path: %s", name)
	}
	parts := []string{}
	for _, part := range strings.Split(slashed, "/") {
		switch part {
		case "", ".":
		case "..":
			return "", fmt.Errorf("Unsafe archive path: %s", name)
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("Unsafe empty archive path: %s", name)
	}
	return strings.Join(parts, "/"), nil
}

// commonPrefix is the directory all entries share, with its "/".
//
// An archive that lists that directory itself (GitHub's do) yields "/", which
// matches nothing: the Rust build behaves so and is matched on purpose.
func commonPrefix(entries []string) string {
	parts := strings.Split(entries[0], "/")
	for i := range parts {
		prefix := strings.Join(parts[:i+1], "/") + "/"
		if slices.ContainsFunc(entries, func(e string) bool { return !strings.HasPrefix(e, prefix) }) {
			return strings.Join(parts[:i], "/") + "/"
		}
	}
	return strings.Join(parts, "/") + "/"
}

// eachEntry walks a .tar.gz, skipping git's global header.
func eachEntry(data []byte, visit func(*tar.Header, io.Reader) error) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.Contains(header.Name, "pax_global_header") {
			continue
		}
		if err := visit(header, reader); err != nil {
			return err
		}
	}
}

// extractTarball unpacks data into target without its top directory. Only
// regular files and directories are allowed: links could redirect writes.
func extractTarball(data []byte, target string) (string, error) {
	// Likely an error page.
	if len(data) < 100 {
		return "", fmt.Errorf("Downloaded content is too small (%d bytes), possibly an error response", len(data))
	}
	var entries []string
	var unsafe error
	err := eachEntry(data, func(h *tar.Header, _ io.Reader) error {
		path, err := safeArchivePath(h.Name)
		unsafe = err
		entries = append(entries, path)
		return err
	})
	switch {
	case unsafe != nil:
		return "", unsafe
	case len(entries) == 0:
		detail, count := "No entries found in tarball", 0
		if err != nil {
			detail, count = "Entry errors: "+err.Error(), 1
		}
		return "", fmt.Errorf("Empty tarball (%d bytes, %d entry errors). %s", len(data), count, detail)
	case err != nil:
		return "", wrap(err, "Failed to read tarball entries - archive may be corrupted or not a valid gzip file")
	}
	prefix := commonPrefix(entries)

	info, err := os.Lstat(target)
	switch {
	case err != nil:
		if err := os.MkdirAll(target, 0o777); err != nil {
			return "", osError(err)
		}
	case info.Mode()&os.ModeSymlink != 0:
		return "", fmt.Errorf("Extraction target is a symlink: %s", target)
	case !info.IsDir():
		return "", fmt.Errorf("Extraction target is not a directory: %s", target)
	}
	// os.Root refuses every path that would leave the directory.
	root, err := os.OpenRoot(target)
	if err != nil {
		return "", osError(err)
	}
	defer root.Close()

	err = eachEntry(data, func(h *tar.Header, content io.Reader) error {
		path, err := safeArchivePath(h.Name)
		if err != nil {
			return err
		}
		relative, ok := strings.CutPrefix(path, prefix)
		if !ok || relative == "" {
			return nil
		}
		switch h.Typeflag {
		case tar.TypeDir:
			return root.MkdirAll(relative, 0o777)
		case tar.TypeReg:
			return writeEntry(root, relative, os.FileMode(h.Mode)&0o777, content)
		}
		return fmt.Errorf("Unsafe archive entry type %q for %s", h.Typeflag, path)
	})
	if err != nil {
		return "", err
	}
	name := strings.TrimRight(prefix, "/")
	return name[strings.LastIndexByte(name, '-')+1:], nil
}

func writeEntry(root *os.Root, path string, mode os.FileMode, content io.Reader) error {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		if err := root.MkdirAll(path[:i], 0o777); err != nil {
			return err
		}
	}
	if info, err := root.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("Archive entry target is a symlink: %s", path)
		}
		if err := root.Remove(path); err != nil {
			return err
		}
	}
	file, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	return errors.Join(err, file.Close())
}
