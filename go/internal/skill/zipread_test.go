package skill

import (
	"archive/zip"
	"bytes"
	"fmt"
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

// methodErrors holds broken contents per compression method, with what the
// released Rust binary says about them.
var methodErrors = []struct {
	method     uint16
	data, want string
}{
	{9, "\xff", "invalid deflate64"},
	{9, "", "Invalid checksum"},
	{12, "XXXXXXXXXX", "bzip2: bz2 header missing"},
	{12, "BZh9", "decompression not finished but EOF reached"},
	{12, "BZh9XXXXXXXXXX", "bzip2: invalid data"},
	{14, "\x09", "i/o error: failed to fill whole buffer"},
	{14, "\x09\x14\x06\x00", "invalid Zip archive: unexpected LZMA properties size of {properties_size}"},
	{14, "\x09\x14\x05\x00\xff\x00\x00\x00\x00", "i/o error: invalid props byte"},
	{14, "\x09\x14\x05\x00\x5d\xff\xff\xff\xff", "i/o error: dict size too large"},
	{14, "\x09\x14\x05\x00\x5d\x00\x00\x00\x00\x01", "i/o error: range decoder first byte is not zero"},
	{14, "\x09\x14\x05\x00\x5d\x00\x00\x00\x00\x00", "i/o error: unexpected end of LZMA input"},
	{14, "\x09\x14\x05\x00\x5d\x00\x00\x00\x00\x00\x00\x00\x00\x00", "unexpected end of LZMA input"},
	{93, "abcdefgh", "Unknown frame descriptor"},
	{93, "", "incomplete frame"},
	{93, "\x28\xb5\x2f\xfd\x20", "incomplete frame"},
	{93, "\x28\xb5\x2f\xfd\x08\x00\x00\x00\x00", "Unsupported frame parameter"},
	{95, "abcdefgh", "invalid XZ magic bytes"},
	{95, "\xfd7zX", "failed to fill whole buffer"},
	{95, "\xfd7zXZ\x00\x00\x04\x00\x00\x00\x00", "XZ stream header CRC32 mismatch"},
	{98, "\x00", "i/o error: failed to fill whole buffer"},
	{98, "\x00\x00\x00\x00\x00\x00", "invalid Zip archive: Invalid PPMd parameter"},
	{98, "\x01\x00\xff\xff\xff\xff", "invalid Zip archive: PPMd range coder initialization failed"},
	{97, "", "compression method not supported: 97"},
}

func writeRaw(t *testing.T, method uint16, data string) string {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.CreateRaw(&zip.FileHeader{Name: "SKILL.md", Method: method,
		CRC32: 1, CompressedSize64: uint64(len(data)), UncompressedSize64: 100})
	must(t, err)
	_, err = f.Write([]byte(data))
	must(t, err)
	must(t, w.Close())
	path := filepath.Join(t.TempDir(), "p.skill")
	must(t, os.WriteFile(path, b.Bytes(), 0o644))
	return path
}

func TestMethodErrors(t *testing.T) {
	for _, c := range methodErrors {
		_, err := ParseSkillFile(writeRaw(t, c.method, c.data))
		if want := "IO error: " + c.want; err == nil || err.Error() != want {
			t.Errorf("%d %q: %v, want %q", c.method, c.data, err, want)
		}
	}
}

// testdata/zip has one package per method; its checksum vouches for the text.
func TestCompressionMethods(t *testing.T) {
	files, _ := filepath.Glob("testdata/zip/*.zip")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	for _, path := range files {
		if s, err := ParseSkillFile(path); err != nil || s.Name != "ab" {
			t.Errorf("%s: %v %v", path, s, err)
		}
	}
}

// Damaged packages get the same verdict and message from both builds.
func TestOracleZip(t *testing.T) {
	run := oracle(t)
	path := filepath.Join(t.TempDir(), "p.skill")
	compare := func(label, path string) {
		t.Helper()
		out, _ := run("add", "skill", "--from", path)
		_, err := ParseSkillFile(path)
		if err == nil {
			// A package that parses then fails hashing, which proves the parse.
			if !strings.Contains(string(out), "Failed to hash skill") {
				t.Errorf("%s: go accepts, rust: %s", label, out)
			}
		} else if !strings.Contains(string(out), err.Error()) {
			t.Errorf("%s: go %v, rust: %s", label, err, out)
		}
	}
	for _, c := range methodErrors {
		compare(fmt.Sprintf("%d %q", c.method, c.data), writeRaw(t, c.method, c.data))
	}

	r := rand.New(rand.NewPCG(3, 4))
	base, err := os.ReadFile(writeZip(t, "ab/SKILL.md", md("ab"), "ab/scripts/a.sh", "echo"))
	must(t, err)
	for i := range 600 {
		data := bytes.Clone(base)
		for range 1 + r.IntN(2) {
			data[r.IntN(len(data))] ^= 1 << r.IntN(8)
		}
		must(t, os.WriteFile(path, data, 0o644))
		compare(fmt.Sprint(i), path)
	}

	files, _ := filepath.Glob("testdata/zip/*.zip")
	for _, file := range files {
		base, err := os.ReadFile(file)
		must(t, err)
		n := 40
		if strings.Contains(file, "zstd") {
			// Damage inside a zstd block can surface under another of its messages.
			n = 1
		}
		for i := range n {
			data := bytes.Clone(base)
			if i > 0 {
				const start = 41 // of the only entry's data
				size := int(le.Uint32(data[18:]))
				data[start+r.IntN(size)] = byte(r.Uint32())
				data[start+r.IntN(min(size, 60))] ^= 1 << r.IntN(8)
			}
			must(t, os.WriteFile(path, data, 0o644))
			compare(fmt.Sprintf("%s %d", file, i), path)
		}
	}
}
