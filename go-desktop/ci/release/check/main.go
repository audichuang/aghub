// Command check looks at the files of a release, all of them, before anybody gets
// them:
//
//	go run ./ci/release/check -version "$TAG" -dir dist
//
// With "gh release download $TAG -D dist" that is also a draft, or a published
// release. It says everything that is wrong and exits 1. It needs 7-Zip 24.01 or
// later in PATH, which opens what the standard library does not.
//
// The names and the keys of latest.json are written out here again, not taken from
// ci/release: they are what installed programs, Homebrew, the README and
// go/internal/remote ask for, whoever makes the files.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"cmp"
	"compress/gzip"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/updater"
)

func main() {
	log.SetFlags(0)
	version := flag.String("version", "", "version of the release, a leading v is dropped")
	dir := flag.String("dir", "dist", "directory with the files of the release and nothing else")
	config := flag.String("config", "../crates/desktop/src-tauri/tauri.conf.json", "the Tauri configuration, whose key and feed the installed apps know")
	key := flag.String("pubkey", "", "file with the public key of the signatures, when that is not the configuration's")
	base := flag.String("url", "https://github.com/audichuang/aghub/releases/download/v{version}", "where the files will be served")
	flag.Parse()

	r := release{version: strings.TrimPrefix(*version, "v"), dir: *dir}
	r.base = strings.ReplaceAll(*base, "{version}", r.version) + "/"
	if !versionPattern.MatchString(r.version) {
		log.Fatalf("check: %q is not a version", *version)
	}
	if err := r.readConfig(*config); err != nil {
		log.Fatal("check: ", err)
	}
	r.signer = r.key
	if *key != "" {
		b, err := os.ReadFile(*key)
		if err != nil {
			log.Fatal("check: ", err)
		}
		r.signer = strings.TrimSpace(string(b))
	}
	if wrong := r.check(); len(wrong) > 0 {
		for _, w := range wrong {
			log.Print("✗ ", w)
		}
		log.Fatalf("check: %d problems in %s", len(wrong), *dir)
	}
	log.Printf("✓ %s: all %d files are there and right", r.version, len(assets(r.version))+1)
}

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// The programs, by the package that each was built from.
const (
	cli = "github.com/audichuang/aghub/go/cmd/aghub-cli"
	api = "github.com/audichuang/aghub/go/cmd/aghub-api"
	app = "github.com/audichuang/aghub/go-desktop"
)

// Every program is some 15 MB or more, and packed at least a third of that. The
// limits are for a file cut short or one with something in it that is not ours.
var minSize, maxSize int64 = 3 << 20, 80 << 20

// asset is a file of a release.
type asset struct {
	name string
	// The program in it, at which path, for which system.
	program, path, goos, goarch string
	alone                       bool     // and nothing else is in it
	keys                        []string // of latest.json; it is signed then
	copyOf                      string
}

func assets(version string) []asset {
	setup, image := "aghub_"+version+"_x64-setup.exe", "aghub_"+version+"_amd64.AppImage"
	disk, bundle := "aghub_"+version+"_aarch64.dmg", "aghub.app/Contents/MacOS/aghub"
	list := []asset{
		{name: disk, program: app, path: bundle, goos: "darwin", goarch: "arm64"},
		{name: "aghub_mac_arm.dmg", copyOf: disk},
		{name: "aghub_aarch64.app.tar.gz", program: app, path: bundle, goos: "darwin", goarch: "arm64",
			keys: []string{"darwin-aarch64", "darwin-aarch64-app"}},
		{name: setup, program: app, path: "aghub.exe", goos: "windows", goarch: "amd64",
			keys: []string{"windows-x86_64", "windows-x86_64-nsis", "windows-x86_64-msi"}},
		{name: "aghub-windows-setup.exe", copyOf: setup},
		{name: "aghub_" + version + "_x64-portable.zip", program: app, path: "aghub.exe", goos: "windows", goarch: "amd64", alone: true},
		{name: image, program: app, path: "aghub", goos: "linux", goarch: "amd64",
			keys: []string{"linux-x86_64", "linux-x86_64-appimage"}},
		{name: "aghub-linux.AppImage", copyOf: image},
		{name: "aghub_" + version + "_amd64.deb", program: app, path: "opt/aghub/aghub", goos: "linux", goarch: "amd64",
			keys: []string{"linux-x86_64-deb"}},
		{name: "aghub-" + version + "-1.x86_64.rpm", program: app, path: "opt/aghub/aghub", goos: "linux", goarch: "amd64",
			keys: []string{"linux-x86_64-rpm"}},
	}
	for _, a := range list {
		if a.keys != nil {
			list = append(list, asset{name: a.name + ".sig"})
		}
	}
	for name, program := range map[string]string{"aghub-cli": cli, "aghub-api": api} {
		for _, t := range [][3]string{
			{"aarch64-apple-darwin.tar.gz", "darwin", "arm64"},
			{"x86_64-unknown-linux-gnu.tar.gz", "linux", "amd64"},
			{"aarch64-unknown-linux-gnu.tar.gz", "linux", "arm64"},
			{"x86_64-pc-windows-msvc.zip", "windows", "amd64"},
			{"aarch64-pc-windows-msvc.zip", "windows", "arm64"},
		} {
			file := name
			if t[1] == "windows" {
				file += ".exe"
			}
			list = append(list, asset{name: name + "-" + t[0], program: program, path: file, goos: t[1], goarch: t[2], alone: true})
		}
	}
	return list
}

type release struct {
	version, dir, base string
	key, endpoint      string // that the installed apps know and the new one has to
	signer             string // the public key of the signatures
}

func (r *release) readConfig(file string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var c struct {
		Plugins struct {
			Updater struct {
				Pubkey    string
				Endpoints []string
			}
		}
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return err
	}
	if c.Plugins.Updater.Pubkey == "" || len(c.Plugins.Updater.Endpoints) == 0 {
		return fmt.Errorf("%s names no updater key or feed", file)
	}
	r.key, r.endpoint = c.Plugins.Updater.Pubkey, c.Plugins.Updater.Endpoints[0]
	return nil
}

// check returns all that is wrong.
func (r *release) check() (wrong []error) {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return []error{err}
	}
	there := map[string]bool{}
	for _, e := range entries {
		there[e.Name()] = e.Type().IsRegular()
	}
	expected := assets(r.version)
	for _, a := range append(expected, asset{name: "latest.json"}) {
		if !there[a.name] {
			wrong = append(wrong, fmt.Errorf("%s is missing", a.name))
		}
	}
	for _, e := range entries {
		if e.Name() != "latest.json" && !slices.ContainsFunc(expected, func(a asset) bool { return a.name == e.Name() }) {
			wrong = append(wrong, fmt.Errorf("%s does not belong to the release", e.Name()))
		}
	}
	for _, a := range expected {
		if !there[a.name] {
			continue
		}
		if err := r.checkAsset(a); err != nil {
			wrong = append(wrong, fmt.Errorf("%s: %w", a.name, err))
		}
	}
	if there["latest.json"] {
		for _, err := range r.checkFeed(expected) {
			wrong = append(wrong, fmt.Errorf("latest.json: %w", err))
		}
	}
	return wrong
}

func (r *release) checkAsset(a asset) error {
	file := filepath.Join(r.dir, a.name)
	switch {
	case a.copyOf != "":
		one, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if other, err := os.ReadFile(filepath.Join(r.dir, a.copyOf)); err == nil && !bytes.Equal(one, other) {
			return fmt.Errorf("is not the same file as %s", a.copyOf)
		}
		return nil
	case a.program == "":
		return nil // a signature, checked with its file
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	var errs []error
	if info.Size() < minSize || info.Size() > maxSize {
		errs = append(errs, fmt.Errorf("%d bytes is not the size of a release's file", info.Size()))
	}
	program, err := a.open(file)
	if err == nil {
		err = r.checkProgram(a, program)
	}
	errs = append(errs, err)
	if a.keys != nil {
		errs = append(errs, r.checkSignature(file))
	}
	return errors.Join(errs...)
}

func (r *release) checkSignature(file string) error {
	signature, err := os.ReadFile(file + ".sig")
	if errors.Is(err, fs.ErrNotExist) {
		return nil // said already
	}
	if err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	return updater.Verify(r.signer, strings.TrimSpace(string(signature)), r.version, f)
}

func (r *release) checkProgram(a asset, program []byte) error {
	info, err := buildinfo.Read(bytes.NewReader(program))
	if err != nil {
		return fmt.Errorf("%s: %w", a.path, err)
	}
	built := map[string]string{}
	for _, s := range info.Settings {
		built[s.Key] = s.Value
	}
	if info.Path != a.program || built["GOOS"] != a.goos || built["GOARCH"] != a.goarch {
		return fmt.Errorf("%s is %s for %s/%s, not %s for %s/%s", a.path, info.Path, built["GOOS"], built["GOARCH"], a.program, a.goos, a.goarch)
	}
	// Go does not record -ldflags beside -trimpath. The smoke test asks the
	// programs that this system can run.
	has := []string{r.version}
	if a.program == app {
		has = append(has, r.key, r.endpoint)
	}
	for _, text := range has {
		if !bytes.Contains(program, []byte(text)) {
			return fmt.Errorf("%s has no %q in it", a.path, text)
		}
	}
	return nil
}

func (r *release) checkFeed(expected []asset) (wrong []error) {
	b, err := os.ReadFile(filepath.Join(r.dir, "latest.json"))
	if err != nil {
		return []error{err}
	}
	var feed struct {
		Version   string
		PubDate   time.Time `json:"pub_date"` // RFC 3339, or the Tauri updater refuses the feed
		Platforms map[string]struct{ URL, Signature string }
	}
	if err := json.Unmarshal(b, &feed); err != nil {
		return []error{err}
	}
	if feed.Version != r.version {
		wrong = append(wrong, fmt.Errorf("version is %q", feed.Version))
	}
	keys := 0
	for _, a := range expected {
		signature, _ := os.ReadFile(filepath.Join(r.dir, a.name+".sig"))
		for _, key := range a.keys {
			keys++
			p, ok := feed.Platforms[key]
			switch {
			case !ok:
				wrong = append(wrong, fmt.Errorf("has no %s", key))
			case p.URL != r.base+a.name:
				wrong = append(wrong, fmt.Errorf("%s leads to %s, not %s", key, p.URL, r.base+a.name))
			case p.Signature == "" || p.Signature != strings.TrimSpace(string(signature)):
				wrong = append(wrong, fmt.Errorf("the signature of %s is not that of %s", key, a.name))
			}
		}
	}
	if len(feed.Platforms) > keys {
		wrong = append(wrong, fmt.Errorf("names %d systems, %d are expected", len(feed.Platforms), keys))
	}
	return wrong
}

// open returns the program in a file, all of which has to be readable.
func (a asset) open(file string) ([]byte, error) {
	var names []string
	var program []byte
	take := func(name string, runs bool, r io.Reader) error {
		name = path.Clean(name)
		names = append(names, name)
		if name != a.path {
			_, err := io.Copy(io.Discard, r)
			return err
		}
		if !runs {
			return fmt.Errorf("%s may not be run", name)
		}
		var err error
		program, err = io.ReadAll(r)
		return err
	}
	var err error
	switch {
	case strings.HasSuffix(a.name, ".tar.gz"):
		err = eachInTar(file, take)
	case strings.HasSuffix(a.name, ".zip"):
		err = eachInZip(file, take)
	default:
		return a.unpack(file)
	}
	if err == nil && program == nil {
		err = fmt.Errorf("%s is not in it, but %q", a.path, names)
	}
	if err == nil && a.alone && len(names) != 1 {
		err = fmt.Errorf("more than %s is in it: %q", a.path, names)
	}
	return program, err
}

func eachInTar(file string, take func(string, bool, io.Reader) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, z) // gzip's checksum is after the archive's end
			return err
		}
		if err == nil {
			err = take(h.Name, h.Typeflag == tar.TypeReg && h.Mode&0o111 == 0o111, t)
		}
		if err != nil {
			return err
		}
	}
}

func eachInZip(file string, take func(string, bool, io.Reader) error) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		r, err := f.Open()
		if err == nil {
			err = errors.Join(take(f.Name, f.Mode().IsRegular(), r), r.Close())
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// magic is what the systems know the formats by; 7-Zip opens a file whatever its
// name says.
var magic = map[string]struct {
	at    int64 // from the end when negative
	bytes string
}{
	".dmg":      {-512, "koly"},
	".exe":      {0, "MZ"},
	".AppImage": {8, "AI\x02"},
	".deb":      {0, "!<arch>\ndebian-binary"},
	".rpm":      {0, "\xed\xab\xee\xdb"},
}

// unpack is open for what 7-Zip reads.
func (a asset) unpack(file string) ([]byte, error) {
	m := magic[filepath.Ext(a.name)]
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	at := m.at
	if at < 0 {
		at += int64(len(data))
	}
	if at < 0 || at > int64(len(data)) || !bytes.HasPrefix(data[at:], []byte(m.bytes)) {
		return nil, fmt.Errorf("is not a whole %s file", filepath.Ext(a.name))
	}
	dir, err := os.MkdirTemp("", "aghub-check")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// A package holds an archive, that one the files.
	for range 4 {
		if err := sevenZip(file, dir, path.Base(a.path)); err != nil {
			return nil, err
		}
		if file, err = find(dir, a.path); err != nil {
			return nil, err
		}
		if strings.HasSuffix(filepath.ToSlash(file), "/"+a.path) {
			return os.ReadFile(file)
		}
		inner := dir + ".inner"
		defer os.RemoveAll(inner)
		if err := os.Rename(file, inner); err != nil {
			return nil, err
		}
		file = inner
	}
	return nil, fmt.Errorf("%s is not in it", a.path)
}

// sevenZip tests the whole of file, then extracts the program and what may hold it.
// A variable for the tests.
var sevenZip = func(file, dir, program string) error {
	tool, err := exec.LookPath("7zz")
	if err != nil {
		tool, err = exec.LookPath("7z")
	}
	if err != nil {
		return err
	}
	// usr/bin/aghub of the Linux packages is a link, which 7-Zip refuses to make.
	for _, args := range [][]string{{"t", file}, {"x", "-y", "-o" + dir, file, "-r", "-xr!usr", program, "*.tar", "*.tar.*", "*.cpio", "*.cpio.*"}} {
		if out, err := exec.Command(tool, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("7-Zip: %w: %s", err, bytes.TrimSpace(out))
		}
	}
	return nil
}

// find is the program below dir, else an archive.
func find(dir, program string) (string, error) {
	var archive, found string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || !d.Type().IsRegular():
		case strings.HasSuffix(filepath.ToSlash(p), "/"+program):
			found = p
		case strings.Contains(d.Name(), ".tar") || strings.Contains(d.Name(), ".cpio"):
			archive = p
		}
		return err
	})
	if err == nil && found == "" && archive == "" {
		err = fmt.Errorf("%s is not in it", program)
	}
	return cmp.Or(found, archive), err
}
