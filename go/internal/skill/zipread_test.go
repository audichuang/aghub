package skill

import (
	"bytes"
	"compress/bzip2"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The expected messages are what the released Rust binary prints for the same
// bytes.
func TestZipErrors(t *testing.T) {
	base, err := os.ReadFile(writeZip(t, "ab/SKILL.md", md("ab"), "ab/scripts/a.sh", "echo"))
	must(t, err)
	central := bytes.Index(base, []byte(sigCentral))
	record := bytes.LastIndex(base, []byte(sigEnd))
	patch := func(at int, with ...byte) []byte {
		out := bytes.Clone(base)
		copy(out[at:], with)
		return out
	}
	const bad = "ZIP error: invalid Zip archive: "
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"empty":        {nil, bad + "Could not find EOCD"},
		"text":         {[]byte("not a zip"), bad + "Could not find EOCD"},
		"short record": {[]byte(sigEnd), bad + "Unexpected end of zip::format::blocks::Zip32CDEBlock"},
		"comment":      {patch(record+20, 1), bad + "EOCD comment exceeds file boundary"},
		"multi disk":   {patch(record+4, 1), bad + "Multi-disk ZIP files are not supported"},
		"offset":       {patch(record+16, 0xff, 0xff, 0xff), bad + "Invalid CDFH offset in EOCD"},
		"central":      {patch(central, 'X'), bad + "Unexpected end of zip::format::blocks::ZipCentralEntryBlock"},
		"local":        {patch(0, 'X'), bad + "Invalid local file header"},
		"name length":  {patch(central+28, 0xff, 0xff), bad + "Variable-length field extends beyond file boundary"},
		"encrypted":    {patch(central+8, 1), "ZIP error: unsupported Zip archive: Password required to decrypt file"},
		"method":       {patch(central+10, 99), "IO error: compression method not supported: 99"},
		"checksum":     {patch(central+16, 1, 2, 3, 4), "IO error: Invalid checksum"},
		"size":         {patch(central+24, 3, 0, 0, 0), "IO error: File is larger than its declared uncompressed size"},
		"truncated":    {patch(central+20, 2, 0, 0, 0), "IO error: incomplete deflate stream"},
		"prefix":       {append([]byte("#!/bin/sh\n"), base...), "ok"},
		"trailer":      {append(bytes.Clone(base), "trailing"...), "ok"},
	} {
		path := filepath.Join(t.TempDir(), "p.skill")
		must(t, os.WriteFile(path, c.data, 0o644))
		got := "ok"
		if _, err := ParseSkillFile(path); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestBzip2Errors(t *testing.T) {
	for data, want := range map[string]string{
		"XXXXXXXXXX":     "bzip2: bz2 header missing",
		"BZh9":           "decompression not finished but EOF reached",
		"BZh9XXXXXXXXXX": "bzip2: invalid data",
	} {
		_, err := io.ReadAll(bzip2Reader{bzip2.NewReader(strings.NewReader(data))})
		if err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %q", data, err, want)
		}
	}
}

// Damaged packages get the same verdict and message from both builds.
func TestOracleZip(t *testing.T) {
	run := oracle(t)
	base, err := os.ReadFile(writeZip(t, "ab/SKILL.md", md("ab"), "ab/scripts/a.sh", "echo"))
	must(t, err)
	r := rand.New(rand.NewPCG(3, 4))
	path := filepath.Join(t.TempDir(), "p.skill")
	for i := range 600 {
		data := bytes.Clone(base)
		for range 1 + r.IntN(2) {
			data[r.IntN(len(data))] ^= 1 << r.IntN(8)
		}
		must(t, os.WriteFile(path, data, 0o644))
		out, _ := run("add", "skill", "--from", path)
		_, err := ParseSkillFile(path)
		switch {
		case err == nil:
			// A package that parses then fails hashing, which proves the parse.
			if !strings.Contains(string(out), "Failed to hash skill") {
				t.Errorf("%d: go accepts, rust: %s", i, out)
			}
		// deflate64, lzma and friends are not in the Go standard library.
		case strings.Contains(err.Error(), "not supported") && strings.Contains(string(out), "Failed to hash skill"):
		case !strings.Contains(string(out), err.Error()):
			t.Errorf("%d: go %v, rust: %s", i, err, out)
		}
	}
}
