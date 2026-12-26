package updater

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// CleanUp removes the bundles that earlier updates replaced. Install leaves them:
// once the executable of a running app is deleted, macOS refuses VoiceOver and
// every other accessibility client of it, until the restart.
func CleanUp() {
	places := []string{filepath.Join(os.TempDir(), staging+"*")}
	if app, err := bundle(); err == nil {
		places = append(places, filepath.Join(filepath.Dir(app), "."+staging+"*"))
	}
	for _, place := range places {
		dirs, _ := filepath.Glob(place)
		for _, dir := range dirs {
			_ = os.RemoveAll(dir)
		}
	}
}

const staging = "aghub-update-"

// bundle is the .app this runs from.
func bundle() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	app := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(app, ".app") {
		return "", errors.New("only an app bundle can update itself")
	}
	return app, nil
}

func install(archive string) error {
	app, err := bundle()
	if err != nil {
		return err
	}
	return replace(app, archive)
}

// replace swaps the bundle at app for the one in the .app.tar.gz.
func replace(app, archive string) (err error) {
	stage, err := stagingDir(app)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(stage)
		}
	}()
	fresh := filepath.Join(stage, "new.app")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		return err
	}
	if err := extract(archive, fresh); err != nil {
		return err
	}
	// The Finder and Launch Services read the bundle again when its date changes.
	now := time.Now()
	if err := os.Chtimes(fresh, now, now); err != nil {
		return err
	}
	old := filepath.Join(stage, "old.app")
	err = swap(app, fresh, old)
	if errors.Is(err, os.ErrPermission) {
		return swapAsAdmin(app, fresh, old)
	}
	return err
}

// stagingDir is on app's volume, where a rename can put it in place at once.
func stagingDir(app string) (string, error) {
	var here, temp unix.Stat_t
	if err := unix.Stat(app, &here); err != nil {
		return "", err
	}
	if unix.Stat(os.TempDir(), &temp) == nil && temp.Dev == here.Dev {
		return os.MkdirTemp("", staging)
	}
	return os.MkdirTemp(filepath.Dir(app), "."+staging)
}

func swap(app, fresh, old string) error {
	err := unix.RenamexNp(fresh, app, unix.RENAME_SWAP)
	if !errors.Is(err, unix.ENOTSUP) && !errors.Is(err, unix.EINVAL) {
		return err
	}
	// exFAT and network volumes cannot swap.
	if err := os.Rename(app, old); err != nil {
		return err
	}
	if err := os.Rename(fresh, app); err != nil {
		return errors.Join(err, os.Rename(old, app))
	}
	return nil
}

const adminScript = `on run argv
	set current to quoted form of item 1 of argv
	set fresh to quoted form of item 2 of argv
	set old to quoted form of item 3 of argv
	do shell script "/bin/mv " & current & " " & old & " && { /bin/mv " & fresh & " " & current & " || { /bin/mv " & old & " " & current & "; exit 1; }; }" with administrator privileges
end run`

// swapAsAdmin asks for the administrator's password, as the Tauri updater does
// for an app this user may not replace.
func swapAsAdmin(app, fresh, old string) error {
	if out, err := exec.Command("/usr/bin/osascript", "-e", adminScript, app, fresh, old).CombinedOutput(); err != nil {
		return fmt.Errorf("replacing %s: %w: %s", app, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// extract unpacks a .app.tar.gz into dir without its first folder, the bundle,
// whose name the user may have changed.
func extract(archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir) // no entry leaves it, through a link neither
	if err != nil {
		return err
	}
	defer root.Close()
	for r := tar.NewReader(gz); ; {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, name, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/"), "/")
		if name == "" {
			continue
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, name)
		case tar.TypeReg:
			var out *os.File
			if out, err = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, h.FileInfo().Mode().Perm()); err == nil {
				_, err = io.Copy(out, r)
				err = errors.Join(err, out.Close())
			}
		default:
			err = fmt.Errorf("%s: unexpected entry in the update", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func installed() bool { return true }
