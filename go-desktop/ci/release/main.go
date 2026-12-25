// Command release makes what a release offers for the system it runs on, from the
// tag's version, into -out:
//
//	go run ./ci/release -version "$TAG" -out dist
//
//	macOS    aghub.app, aghub_aarch64.app.tar.gz, aghub_<version>_aarch64.dmg
//	Windows  aghub_<version>_x64-setup.exe, aghub_<version>_x64-portable.zip
//	both     latest-<system>.json, this system's part of latest.json
//
// The names are those of the Tauri releases. Secrets come from the environment
// and are optional: TAURI_SIGNING_PRIVATE_KEY (and _PASSWORD) signs the updates,
// without which there is no latest-<system>.json; APPLE_SIGNING_IDENTITY, a
// certificate in the keychain, signs the app, which is else signed ad hoc;
// NOTARIZE=1 has Apple notarize it, with the
// credentials "notarytool store-credentials aghub-release" keeps.
package main

import (
	"archive/zip"
	"cmp"
	"compress/flate"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "embed"
)

//go:embed installer.nsi
var installer []byte

const (
	name       = "aghub"
	identifier = "com.akrc.aghub"
	// The second part of the identifier, as Tauri's bundler takes it: the key of
	// the installed location is under it.
	publisher = "akrc"
	tauriDir  = "crates/desktop/src-tauri"
	// The bundler's CLI signs the updates, so that the format is its own.
	tauriCLI = "@tauri-apps/cli@2.12.4"
)

func main() {
	log.SetFlags(0)
	version := flag.String("version", "", "version of the release, a leading v is dropped")
	out := flag.String("out", "dist", "directory for the artifacts")
	config := flag.String("config", "", "JSON file laid over the updater settings of the Tauri configuration, for tests")
	base := flag.String("url", "https://github.com/audichuang/aghub/releases/download/v{version}", "where the artifacts will be served")
	flag.Parse()
	v := strings.TrimPrefix(*version, "v")
	if v == "" {
		log.Fatal("release: -version is missing")
	}
	if err := release(v, *out, *config, strings.ReplaceAll(*base, "{version}", v)); err != nil {
		log.Fatal("release: ", err)
	}
}

func release(version, out, config, base string) error {
	root, err := output(exec.Command("git", "rev-parse", "--show-toplevel"))
	if err != nil {
		return err
	}
	root = filepath.FromSlash(root)
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(out, ".work-") // on the volume of out, for the renames
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	key, endpoint, err := updaterSettings(filepath.Join(root, tauriDir, "tauri.conf.json"), config)
	if err != nil {
		return err
	}
	if err := build(root, work, version, key, endpoint); err != nil {
		return err
	}
	// The artifact of the updater, and the names the feed has it under.
	var update string
	var keys []string
	switch runtime.GOOS {
	case "darwin":
		update, err = packMac(filepath.Join(work, "darwin-arm64"), out, version)
		keys = []string{"darwin-aarch64", "darwin-aarch64-app"}
	case "windows":
		update, err = packWindows(root, filepath.Join(work, "windows-amd64"), out, version)
		// The MSI is no more: an app it installed takes the setup, which removes it.
		keys = []string{"windows-x86_64", "windows-x86_64-nsis", "windows-x86_64-msi"}
	default:
		err = errors.ErrUnsupported
	}
	if err != nil {
		return err
	}
	if os.Getenv("TAURI_SIGNING_PRIVATE_KEY") == "" {
		log.Print("TAURI_SIGNING_PRIVATE_KEY is not set: the update is not signed and gets no feed")
		return nil
	}
	return writeFeed(out, update, version, base, keys)
}

// updaterSettings reads the public key and the feed's address from the Tauri
// configuration, whose installed builds know no others.
func updaterSettings(files ...string) (key, endpoint string, err error) {
	for _, file := range files {
		if file == "" {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", "", err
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
			return "", "", fmt.Errorf("%s: %w", file, err)
		}
		key = cmp.Or(c.Plugins.Updater.Pubkey, key)
		if e := c.Plugins.Updater.Endpoints; len(e) > 0 {
			endpoint = e[0]
		}
	}
	if key == "" || endpoint == "" {
		return "", "", errors.New("the Tauri configuration names no updater key or endpoint")
	}
	return key, endpoint, nil
}

// build runs mygo build into work.
func build(root, work, version, key, endpoint string) error {
	desktop := filepath.Join(root, "go-desktop")
	find := exec.Command("go", "run", "./ci/overlay")
	find.Dir = filepath.Join(root, "go")
	overlay, err := output(find)
	if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Dir(overlay))
	platform := map[string]string{"darwin": "darwin/arm64", "windows": "windows/amd64"}[runtime.GOOS]
	list := exec.Command("go", "list", "-m", "-f", "{{.Version}}", "github.com/egoist/mygo")
	list.Dir = desktop
	mygo, err := output(list)
	if err != nil {
		return err
	}
	args := []string{"run", "github.com/egoist/mygo/cmd/mygo@" + mygo, "build", "-platform", platform, "-version", version, "-o", work}
	if identity := os.Getenv("APPLE_SIGNING_IDENTITY"); identity != "" {
		args = append(args, "-sign", identity)
	}
	if os.Getenv("NOTARIZE") == "" {
		args = append(args, "-skip-notarize")
	}
	// MyGo's own Windows installer is not used: it installs elsewhere, under
	// another name, beside the copy to replace. Building it fetches NSIS, though.
	cmd := exec.Command("go", append(args, "ci/release")...)
	cmd.Dir = desktop
	const module = "github.com/audichuang/aghub/go-desktop/internal/"
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-overlay="+overlay,
		"MYGO_LDFLAGS=-X "+module+"platform.name="+name+" -X "+module+"updater.publicKey="+key+" -X "+module+"updater.endpoint="+endpoint)
	return run(cmd)
}

func packMac(work, out, version string) (update string, err error) {
	bundle := filepath.Join(out, name+".app")
	if err := os.RemoveAll(bundle); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(work, name+".app"), bundle); err != nil {
		return "", err
	}
	images, err := filepath.Glob(filepath.Join(work, "*.dmg"))
	if err != nil || len(images) != 1 {
		return "", fmt.Errorf("mygo build made %d disk images: %v", len(images), err)
	}
	if err := os.Rename(images[0], filepath.Join(out, name+"_"+version+"_aarch64.dmg")); err != nil {
		return "", err
	}
	update = filepath.Join(out, name+"_aarch64.app.tar.gz")
	tar := exec.Command("/usr/bin/tar", "-czf", update, "-C", out, name+".app")
	tar.Env = append(os.Environ(), "COPYFILE_DISABLE=1") // no ._ files, which would break the signature
	return update, run(tar)
}

func packWindows(root, work, out, version string) (update string, err error) {
	exe := filepath.Join(work, name+".exe")
	stem := filepath.Join(out, name+"_"+version+"_x64")
	if err := portable(exe, stem+"-portable.zip"); err != nil {
		return "", err
	}
	nsis, err := makensis()
	if err != nil {
		return "", err
	}
	script := filepath.Join(work, "installer.nsi")
	if err := os.WriteFile(script, installer, 0o644); err != nil {
		return "", err
	}
	numbers, _, _ := strings.Cut(version, "-")
	update = stem + "-setup.exe"
	return update, run(exec.Command(nsis, "-V2", "-WX", "-INPUTCHARSET", "UTF8",
		"-DVERSION="+version, "-DFILEVERSION="+numbers+".0", "-DPUBLISHER="+publisher, "-DIDENTIFIER="+identifier,
		"-DEXE="+exe, "-DICON="+filepath.Join(root, tauriDir, "icons", "icon.ico"), "-DOUT="+update, script))
}

func portable(exe, file string) error {
	in, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Method = zip.Deflate
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestCompression) })
	w, err := z.CreateHeader(header)
	if err == nil {
		_, err = io.Copy(w, in)
	}
	return errors.Join(err, z.Close(), f.Close())
}

// makensis is the installed one, else what MyGo fetched.
func makensis() (string, error) {
	if p, err := exec.LookPath("makensis"); err == nil {
		return p, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	places, _ := filepath.Glob(filepath.Join(cache, "mygo", "nsis-*", "makensis.exe"))
	for _, p := range append(places, filepath.Join(os.Getenv("ProgramFiles(x86)"), "NSIS", "makensis.exe")) {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("makensis not found")
}

// writeFeed signs the update and describes it as latest.json does.
func writeFeed(out, update, version, base string, keys []string) error {
	sign := []string{tauriCLI, "signer", "sign", "--app-version", version}
	if os.Getenv("TAURI_SIGNING_PRIVATE_KEY_PASSWORD") == "" {
		sign = append(sign, "--password", "") // or it asks for one
	}
	if err := run(exec.Command("bunx", append(sign, update)...)); err != nil {
		return err
	}
	signature, err := os.ReadFile(update + ".sig")
	if err != nil {
		return err
	}
	type artifact struct {
		Signature string `json:"signature"`
		URL       string `json:"url"`
	}
	platforms := map[string]artifact{}
	for _, key := range keys {
		platforms[key] = artifact{strings.TrimSpace(string(signature)), base + "/" + filepath.Base(update)}
	}
	b, err := json.MarshalIndent(map[string]any{
		"version": version, "notes": "", "pub_date": time.Now().UTC().Format(time.RFC3339), "platforms": platforms,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "latest-"+runtime.GOOS+".json"), append(b, '\n'), 0o644)
}

func output(cmd *exec.Cmd) (string, error) {
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	return strings.TrimSpace(string(b)), err
}

func run(cmd *exec.Cmd) error {
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(cmd.Path), err)
	}
	return nil
}
