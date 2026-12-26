package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

const version = "2.45.0"

// newKey is a minisign key pair, as the Tauri tools make them.
func newKey(t *testing.T) (public string, sign func(file []byte, version string) string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	public = b64([]byte("untrusted comment: test\n" + b64([]byte("Ed12345678"+string(pub))) + "\n"))
	return public, func(file []byte, version string) string {
		digest := blake2b.Sum512(file)
		sig := ed25519.Sign(priv, digest[:])
		comment := "timestamp:1\tfile:x\tversion:" + version
		global := ed25519.Sign(priv, append(bytes.Clone(sig), comment...))
		return b64([]byte("untrusted comment: test\n" + b64([]byte("ED12345678"+string(sig))) +
			"\ntrusted comment: " + comment + "\n" + b64(global) + "\n"))
	}
}

// build compiles a program of that package path that holds text.
func build(t *testing.T, program, goos, goarch, text string) []byte {
	t.Helper()
	dir := t.TempDir()
	module, sub := program, "."
	if i := strings.Index(program, "/cmd/"); i > 0 {
		module, sub = program[:i], "."+program[i:]
	}
	put(t, filepath.Join(dir, "go.mod"), []byte("module "+module+"\n\ngo 1.24\n"))
	put(t, filepath.Join(dir, sub, "main.go"), []byte("package main\n\nvar text string\n\nfunc main() { println(text) }\n"))
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w -X main.text="+text, "-o", "out", sub)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func put(t *testing.T, file string, data []byte) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, data, 0o644)); err != nil {
		t.Fatal(err)
	}
}

// pack is an archive as the name wants it. What 7-Zip opens is a zip here,
// between the bytes the format is known by.
func pack(t *testing.T, name string, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if strings.HasSuffix(name, ".tar.gz") {
		z := gzip.NewWriter(&b)
		w := tar.NewWriter(z)
		for file, data := range files {
			if err := w.WriteHeader(&tar.Header{Name: file, Mode: 0o755, Size: int64(len(data))}); err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(data)
		}
		if err := errors.Join(w.Close(), z.Close()); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	m := magic[filepath.Ext(name)]
	if m.at >= 0 {
		b.Write(make([]byte, m.at))
		b.WriteString(m.bytes)
	}
	w := zip.NewWriter(&b)
	for file, data := range files {
		f, err := w.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if m.at < 0 {
		b.WriteString(m.bytes)
		b.Write(make([]byte, -int(m.at)-len(m.bytes)))
	}
	return b.Bytes()
}

func unzip(file, dir, program string) error {
	return eachInZipOrFail(file, func(name string, data []byte) error {
		if path.Base(name) != program {
			return nil
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		return errors.Join(os.MkdirAll(filepath.Dir(target), 0o755), os.WriteFile(target, data, 0o755))
	})
}

func eachInZipOrFail(file string, do func(string, []byte) error) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			return err
		}
		var b bytes.Buffer
		_, err = b.ReadFrom(r)
		if err := errors.Join(err, do(f.Name, b.Bytes())); err != nil {
			return err
		}
	}
	return nil
}

func TestCheck(t *testing.T) {
	defer func(f func(string, string, string) error, n int64) { sevenZip, minSize = f, n }(sevenZip, minSize)
	sevenZip, minSize = unzip, 100<<10

	key, sign := newKey(t)
	_, stranger := newKey(t)
	good := release{version: version, base: "https://example.com/v" + version + "/", key: "the-apps-key", endpoint: "https://example.com/latest.json", signer: key}
	programs := map[string][]byte{}
	program := func(a asset, version string) []byte {
		id := a.program + a.goos + a.goarch + version
		if programs[id] == nil {
			programs[id] = build(t, a.program, a.goos, a.goarch, version+"|"+good.key+"|"+good.endpoint)
		}
		return programs[id]
	}
	files := map[string][]byte{}
	platforms := map[string]map[string]string{}
	byName := map[string]asset{}
	for _, a := range assets(version) {
		byName[a.name] = a
		switch {
		case a.copyOf != "":
			files[a.name] = files[a.copyOf]
		case a.program != "":
			files[a.name] = pack(t, a.name, map[string][]byte{a.path: program(a, version)})
			for _, k := range a.keys {
				files[a.name+".sig"] = []byte(sign(files[a.name], version))
				platforms[k] = map[string]string{"url": good.base + a.name, "signature": string(files[a.name+".sig"])}
			}
		}
	}
	feed := func(change func(map[string]any, map[string]map[string]string)) []byte {
		all := map[string]map[string]string{}
		for k, p := range platforms {
			all[k] = map[string]string{"url": p["url"], "signature": p["signature"]}
		}
		f := map[string]any{"version": version, "notes": "", "pub_date": "2026-12-26T00:00:00Z", "platforms": all}
		if change != nil {
			change(f, all)
		}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	files["latest.json"] = feed(nil)
	if len(files) != 26 {
		t.Errorf("%d files", len(files))
	}

	const (
		dmg    = "aghub_2.45.0_aarch64.dmg"
		setup  = "aghub_2.45.0_x64-setup.exe"
		bundle = "aghub_aarch64.app.tar.gz"
		cliX64 = "aghub-cli-x86_64-unknown-linux-gnu.tar.gz"
		cliArm = "aghub-cli-aarch64-unknown-linux-gnu.tar.gz"
		apiWin = "aghub-api-aarch64-pc-windows-msvc.zip"
	)
	type set = map[string][]byte
	cut := func(name string) func(set) { return func(s set) { s[name] = s[name][:len(s[name])*3/4] } }
	for name, c := range map[string]struct {
		change func(set)
		want   []string // nothing: all is well
	}{
		"as it should be": {func(set) {}, nil},
		"missing":         {func(s set) { delete(s, apiWin) }, []string{apiWin + " is missing"}},
		"renamed": {func(s set) { s["aghub-2.45.0.dmg"] = s[dmg]; delete(s, dmg) },
			[]string{dmg + " is missing", "aghub-2.45.0.dmg does not belong"}},
		"no feed":                       {func(s set) { delete(s, "latest.json") }, []string{"latest.json is missing"}},
		"the feed of one system":        {func(s set) { s["latest-darwin.json"] = s["latest.json"] }, []string{"latest-darwin.json does not belong"}},
		"a tar.gz cut short":            {cut(cliX64), []string{cliX64 + ": "}},
		"only the checksum missing":     {func(s set) { s[cliX64] = s[cliX64][:len(s[cliX64])-4] }, []string{cliX64 + ": unexpected EOF"}},
		"a zip cut short":               {cut(apiWin), []string{apiWin + ": zip: not a valid zip file"}},
		"a disk image cut short":        {cut(dmg), []string{dmg + ": is not a whole .dmg file"}},
		"a setup cut short":             {cut(setup), []string{setup + ": "}},
		"an empty file":                 {func(s set) { s[setup] = nil }, []string{setup + ": 0 bytes", "is not a whole .exe file"}},
		"a web page for a package":      {func(s set) { s["aghub_2.45.0_amd64.deb"] = []byte("<html>") }, []string{"is not a whole .deb file"}},
		"the program of another CPU":    {func(s set) { s[cliX64] = s[cliArm] }, []string{cliX64 + ": aghub-cli is " + cli + " for linux/arm64, not"}},
		"the program of another system": {func(s set) { s[cliArm] = s["aghub-cli-aarch64-apple-darwin.tar.gz"] }, []string{"for darwin/arm64, not"}},
		"an app of another CPU": {func(s set) {
			a := byName[dmg]
			a.goarch = "amd64"
			s[dmg] = pack(t, dmg, set{a.path: program(a, version)})
		}, []string{dmg + ": aghub.app/Contents/MacOS/aghub is " + app + " for darwin/amd64, not", "aghub_mac_arm.dmg: is not the same file"}},
		"the other program": {func(s set) { s[cliX64] = s["aghub-api-x86_64-unknown-linux-gnu.tar.gz"] }, []string{cliX64 + ": aghub-cli is not in it"}},
		"the other program under its name": {func(s set) {
			a := byName["aghub-api-x86_64-unknown-linux-gnu.tar.gz"]
			s[cliX64] = pack(t, cliX64, set{"aghub-cli": program(a, version)})
		}, []string{"aghub-cli is " + api}},
		"something beside the program": {func(s set) {
			s[cliX64] = pack(t, cliX64, set{"aghub-cli": program(byName[cliX64], version), "README": nil})
		}, []string{cliX64 + ": more than aghub-cli is in it"}},
		"the program of another version": {func(s set) {
			s[cliX64] = pack(t, cliX64, set{"aghub-cli": program(byName[cliX64], "2.44.9")})
		}, []string{cliX64 + `: aghub-cli has no "2.45.0" in it`}},
		"a new file under the old signature": {func(s set) {
			s[bundle] = pack(t, bundle, set{byName[bundle].path: program(byName[bundle], version), "x": nil})
		},
			[]string{bundle + ": the signature of the update does not match"}},
		"signed by a stranger":      {func(s set) { s[setup+".sig"] = []byte(stranger(s[setup], version)) }, []string{setup + ": the signature of the update does not match", "the signature of windows-x86_64 is not"}},
		"signed as another version": {func(s set) { s[setup+".sig"] = []byte(sign(s[setup], "2.44.3")) }, []string{setup + ": the update is not signed as version 2.45.0"}},
		"a feed of another version": {func(s set) {
			s["latest.json"] = feed(func(f map[string]any, _ map[string]map[string]string) { f["version"] = "2.44.3" })
		}, []string{`version is "2.44.3"`}},
		"a feed without a date": {func(s set) {
			s["latest.json"] = feed(func(f map[string]any, _ map[string]map[string]string) { f["pub_date"] = "today" })
		}, []string{"latest.json: "}},
		"a feed that lost a system": {func(s set) {
			s["latest.json"] = feed(func(_ map[string]any, p map[string]map[string]string) { delete(p, "windows-x86_64-msi") })
		}, []string{"has no windows-x86_64-msi"}},
		"a feed with one too many": {func(s set) {
			s["latest.json"] = feed(func(_ map[string]any, p map[string]map[string]string) { p["darwin-x86_64"] = p["darwin-aarch64"] })
		}, []string{"names 10 systems, 9"}},
		"a feed that leads elsewhere": {func(s set) {
			s["latest.json"] = feed(func(_ map[string]any, p map[string]map[string]string) { p["linux-x86_64"]["url"] = good.base + "x" })
		}, []string{"linux-x86_64 leads to"}},
	} {
		t.Run(name, func(t *testing.T) {
			changed := set{}
			for file, data := range files {
				changed[file] = data
			}
			c.change(changed)
			r := good
			r.dir = t.TempDir()
			for file, data := range changed {
				put(t, filepath.Join(r.dir, file), data)
			}
			said := errors.Join(r.check()...)
			if len(c.want) == 0 && said != nil {
				t.Error(said)
			}
			for _, w := range c.want {
				if said == nil || !strings.Contains(said.Error(), w) {
					t.Errorf("%v\nwant %s", said, w)
				}
			}
		})
	}
}

// What the installed apps trust and ask is in the repository's configuration.
func TestReadsTheConfiguration(t *testing.T) {
	var r release
	if err := r.readConfig("../../../../crates/desktop/src-tauri/tauri.conf.json"); err != nil || !strings.HasSuffix(r.endpoint, "/latest.json") {
		t.Error(r, err)
	}
}
