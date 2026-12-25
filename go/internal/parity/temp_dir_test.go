package parity

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoTempDir points the temp dir at a folder that is not there, which the
// strict full disk run first showed to differ.
func TestNoTempDir(t *testing.T) {
	random := regexp.MustCompile(`\.tmp\w{6}`)
	base := tempBase(t)
	for _, command := range []string{
		"source diff https://fixture.invalid/o/r.git -g",
		"source sync https://fixture.invalid/o/r.git -g --install-missing --yes --json",
	} {
		var seen [2]result
		for i, bin := range []string{oracleBin, goBin} {
			s := newSandbox(t, base, []string{"o", "g"}[i])
			// The oracle asks Windows for TEMP, unix for TMPDIR.
			for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
				s.Vars[key] = filepath.Join(s.Root, "missing")
			}
			r := s.exec(bin, line(command)...)
			clean := func(out string) string {
				// The message quotes the path, and JSON the message.
				out = strings.ReplaceAll(out, strings.ReplaceAll(s.Root, `\`, `\\\\`), "<ROOT>")
				return random.ReplaceAllString(s.normalize(out), ".tmp*")
			}
			r.stdout, r.stderr = clean(r.stdout), clean(r.stderr)
			seen[i] = r
		}
		if seen[0] != seen[1] || seen[1].code == 0 {
			t.Errorf("%s:\noracle %+v\ngo     %+v", command, seen[0], seen[1])
		}
	}
}
