package audit

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/paths"
)

// kind is what decides which rules read a file.
type kind int

const (
	other kind = iota
	markdown
	javascript
	python
	shell
	powershell
	batch // cmd, VBScript and other scripts with no rules of their own
)

var extensions = map[string]kind{
	".md": markdown, ".markdown": markdown, ".mdx": markdown, ".mdc": markdown,
	".js": javascript, ".mjs": javascript, ".cjs": javascript, ".jsx": javascript,
	".ts": javascript, ".tsx": javascript, ".mts": javascript, ".cts": javascript,
	".py": python, ".pyw": python,
	".sh": shell, ".bash": shell, ".zsh": shell, ".fish": shell, ".command": shell,
	".ps1": powershell, ".psm1": powershell,
	".bat": batch, ".cmd": batch, ".vbs": batch, ".rb": batch, ".pl": batch, ".php": batch, ".lua": batch,
}

// Files an agent obeys without being asked to.
var agentFiles = map[string]bool{
	"claude.md": true, "agents.md": true, "gemini.md": true, ".cursorrules": true, ".windsurfrules": true,
	".clinerules": true, "copilot-instructions.md": true,
}

func shebang(head []byte) kind {
	if !bytes.HasPrefix(head, []byte("#!")) {
		return other
	}
	line, _, _ := bytes.Cut(head, []byte("\n"))
	for _, k := range []struct {
		word string
		kind kind
	}{{"python", python}, {"node", javascript}, {"deno", javascript}, {"bun", javascript}, {"pwsh", powershell}, {"sh", shell}} {
		if bytes.Contains(line, []byte(k.word)) {
			return k.kind
		}
	}
	return batch
}

var machO = []string{"\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe"}

// Zip containers that are documents.
var documents = map[string]bool{
	".docx": true, ".docm": true, ".dotx": true, ".xlsx": true, ".xlsm": true, ".pptx": true, ".potx": true,
	".odt": true, ".ods": true, ".odp": true, ".epub": true,
}

// opaque names a file no rule can read into: what it is, "" for neither.
func opaque(ext string, head []byte) (rule, what string) {
	magic := func(prefix string) bool { return bytes.HasPrefix(head, []byte(prefix)) }
	switch {
	case magic("MZ\x90") || magic("MZ") && bytes.IndexByte(head, 0) >= 0:
		return "native-executable", "Windows executable"
	case magic("\x7fELF"):
		return "native-executable", "ELF executable"
	case slices.ContainsFunc(machO, magic):
		return "native-executable", "Mach-O or Java binary"
	}
	switch ext {
	case ".exe", ".dll", ".scr", ".msi", ".so", ".dylib", ".node", ".com", ".sys", ".jar", ".class":
		return "native-executable", ext + " file"
	case ".pyc", ".pyo", ".wasm":
		return "compiled-code", ext + " file"
	case ".zip", ".skill", ".gz", ".tgz", ".tar", ".bz2", ".xz", ".zst", ".7z", ".rar", ".cab", ".iso", ".dmg", ".pkg":
		return "archive", ext + " file"
	}
	if documents[ext] {
		return "", ""
	}
	if magic("PK\x03\x04") || magic("\x1f\x8b") || magic("7z\xbc\xaf") || magic("Rar!") || magic("\xfd7zXZ") ||
		magic("\x28\xb5\x2f\xfd") || len(head) > 262 && string(head[257:262]) == "ustar" {
		return "archive", "compressed or packed data"
	}
	return "", ""
}

var opaqueRules = map[string]struct {
	severity Severity
	why      string
}{
	"native-executable": {Block, "A compiled program inside a skill cannot be reviewed and runs with your permissions."},
	"compiled-code":     {Warn, "Compiled code cannot be reviewed."},
	"archive":           {Warn, "The content of an archive is not checked, and a script can unpack and run it."},
}

// vendorDir is the outermost folder of bundled dependencies holding rel.
func vendorDir(rel string) (string, Severity) {
	parts := strings.Split(rel, "/")
	for i, part := range parts[:len(parts)-1] {
		switch part {
		case "node_modules", "site-packages", "__pypackages__":
			return strings.Join(parts[:i+1], "/"), Block
		case "vendor", "third_party":
			return strings.Join(parts[:i+1], "/"), Warn
		}
	}
	return "", ""
}

// lineMax bounds what of one line is held; a longer line is read in pieces that
// overlap, so a pattern on the seam is still seen.
const (
	lineMax = 64 << 10
	overlap = 1 << 10
)

func (s *scanner) file(rel string) {
	full := paths.Join(s.root, filepath.FromSlash(rel))
	f, err := os.Open(full)
	if err != nil {
		s.unchecked(Warn, rel, "the file cannot be read")
		return
	}
	defer f.Close()
	s.report.Files++
	hash := sha256.New()
	in := bufio.NewReaderSize(io.TeeReader(f, hash), lineMax)
	head, _ := in.Peek(4096)

	base := strings.ToLower(path.Base(rel))
	ext := path.Ext(base)
	k := extensions[ext]
	if k == other {
		k = shebang(head)
	}
	if agentFiles[base] {
		k = markdown
		s.add(Finding{
			Rule: "agent-instructions-file", Severity: Info, File: rel,
			Why: "An agent that opens this folder follows the file without being asked to.",
		}, nil)
	}
	if k != other && k != markdown {
		s.report.Scripts = append(s.report.Scripts, clean(rel))
	}
	if dir, severity := vendorDir(rel); dir != "" {
		v := s.vendored[dir]
		if v == nil {
			v = &vendor{severity: severity, digest: make([]byte, sha256.Size)}
			s.vendored[dir] = v
		}
		// The package folder right below, past an @scope.
		parts := strings.Split(strings.TrimPrefix(rel, dir+"/"), "/")
		name := parts[0]
		if strings.HasPrefix(name, "@") && len(parts) > 1 {
			name += "/" + parts[1]
		}
		if len(v.names) < 8 && !slices.Contains(v.names, name) && !strings.HasPrefix(name, ".") {
			v.names = append(v.names, name)
		}
		defer func() {
			sum := sha256.Sum256([]byte(rel + s.report.digests[rel]))
			for i := range v.digest {
				v.digest[i] ^= sum[i]
			}
		}()
	}
	// Runs before the vendor digest above, which reads it.
	defer func() {
		if _, err := io.Copy(io.Discard, in); err != nil {
			s.unchecked(Warn, rel, "the file cannot be read")
		}
		s.report.digests[rel] = hex.EncodeToString(hash.Sum(nil))
	}()

	utf16Order := byteOrder(head)
	if rule, what := opaque(ext, head); rule != "" && (k == other || rule != "archive") {
		r := opaqueRules[rule]
		io.Copy(io.Discard, in)
		s.add(Finding{Rule: rule, Severity: r.severity, File: rel, Excerpt: clean(what), Why: r.why, key: hex.EncodeToString(hash.Sum(nil))}, nil)
		return
	}
	// A NUL does not make a script binary: interpreters run it all the same.
	if k == other && utf16Order == nil && bytes.IndexByte(head, 0) >= 0 {
		return
	}
	var lines *bufio.Reader = in
	if utf16Order != nil {
		lines = bufio.NewReaderSize(&utf16Reader{in: in, order: utf16Order}, lineMax)
	}
	s.text(rel, base, k, lines)
}

// text feeds the lines of a file to the rules.
func (s *scanner) text(rel, base string, k kind, in *bufio.Reader) {
	t := &textFile{s: s, rel: rel, kind: k, skillMD: base == "skill.md"}
	var tail, joined []byte
	number, start := 1, 1
	for {
		piece, err := in.ReadSlice('\n')
		ended := err == nil || !errors.Is(err, bufio.ErrBufferFull)
		if len(piece) > 0 {
			line := bytes.TrimRight(piece, "\r\n")
			switch {
			case len(tail) > 0:
				line = append(append([]byte{}, tail...), line...)
			case len(joined) > 0:
				line = append(joined, line...)
			default:
				start = number
			}
			tail, joined = nil, nil
			// A command continued with a backslash is one command.
			if ended && err == nil && bytes.HasSuffix(line, []byte("\\")) && len(line) < lineMax/2 {
				joined = append(append([]byte{}, line[:len(line)-1]...), ' ')
			} else {
				t.line(start, string(line))
				if !ended {
					tail = append([]byte{}, line[max(0, len(line)-overlap):]...)
				}
			}
		}
		if err == nil {
			number++
		} else if !errors.Is(err, bufio.ErrBufferFull) {
			break
		}
	}
	if len(joined) > 0 {
		t.line(start, string(joined))
	}
	t.done()
}

func byteOrder(head []byte) binary.ByteOrder {
	switch {
	case bytes.HasPrefix(head, []byte{0xff, 0xfe}):
		return binary.LittleEndian
	case bytes.HasPrefix(head, []byte{0xfe, 0xff}):
		return binary.BigEndian
	}
	return nil
}

// utf16Reader reads UTF-16 as UTF-8: PowerShell scripts often are.
type utf16Reader struct {
	in      *bufio.Reader
	order   binary.ByteOrder
	pending []byte
	started bool
}

func (r *utf16Reader) unit() (rune, error) {
	var b [2]byte
	if _, err := io.ReadFull(r.in, b[:]); err != nil {
		return 0, io.EOF
	}
	return rune(r.order.Uint16(b[:])), nil
}

func (r *utf16Reader) Read(p []byte) (int, error) {
	for len(r.pending) < len(p) {
		c, err := r.unit()
		if err != nil {
			break
		}
		if utf16.IsSurrogate(c) {
			low, _ := r.unit()
			c = utf16.DecodeRune(c, low)
		}
		if !r.started {
			r.started = true
			if c == 0xfeff {
				continue
			}
		}
		r.pending = utf8.AppendRune(r.pending, c)
	}
	if len(r.pending) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
