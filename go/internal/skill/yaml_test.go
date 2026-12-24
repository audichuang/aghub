package skill

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const yamlHead = "---\nname: a\ndescription: d\n"

// Both tables are the output of the Rust binary (aghub-cli 2.44.3) for the same
// frontmatter lines.
func TestYAMLVersion(t *testing.T) {
	for lines, want := range map[string]string{
		"version: {a: 1, b: \"x\"}":                  "a: 1\nb: x",
		"version:\n  - \"1\"\n  - - yes\n    - null": "- '1'\n- - yes\n  - null",
		"version: [1, -1, 1.0, -0.0, 1e21, 1e16, 1.5e-7, 0.00001, .nan, -.inf, 18446744073709551615]":                                                "- 1\n- -1\n- 1.0\n- -0.0\n- 1e21\n- 1e16\n- 1.5e-7\n- 0.00001\n- .nan\n- -.inf\n- 18446744073709551615",
		"version: [\"true\", \"007\", \"\", \"a: b\", \"#x\", \" lead\", \"tab\\there\", \"nl\\nb\", \"nl\\n\\n\", \"nbsp\\u00a0\", \"bom\\ufeff\"]": "- 'true'\n- '007'\n- ''\n- 'a: b'\n- '#x'\n- ' lead'\n- \"tab\\there\"\n- |-\n  nl\n  b\n- |+\n  nl\n\n- nbsp\u00a0\n- \"bom\\uFEFF\"",
		"version: {? [a, b]: c, ? \"m\\nn\": !x d}": "? - a\n  - b\n: c\n? |-\n  m\n  n\n: !x d",
		"version:\n  - |+\n    keep\n\n":            "- |+\n  keep",
		"version: !foo [a]":                         "!foo\n- a",
		"version: [{? !y a: b}]":                    "",
		"version: []":                               "[]",
		"version: {x: {}}":                          "x: {}",
		"version: 1e3":                              "1000",
		"version: ! ":                               "!<%21> null",
		"version: [! a, !b%20c [], a? b]":           "- !<%21> a\n- !b%20c []\n- a? b",
		"version: -0.0":                             "-0",
	} {
		s, err := ParseSkillMD(yamlHead + lines + "\n---\n")
		if err != nil || s.Version == nil || *s.Version != want {
			got := "<none>"
			if s.Version != nil {
				got = *s.Version
			}
			t.Errorf("%q: got %q (%v), want %q", lines, got, err, want)
		}
	}
}

func TestYAMLErrors(t *testing.T) {
	for lines, want := range map[string]string{
		"description2: a: b":               "mapping values are not allowed in this context at line 4 column 16",
		"x: [b":                            "did not find expected ',' or ']' at line 5 column 1, while parsing a flow sequence at line 4 column 4",
		"x: {a":                            "did not find expected ',' or '}' at line 5 column 1, while parsing a flow mapping at line 4 column 4",
		"x: \"abc":                         "found unexpected end of stream at line 5 column 1, while scanning a quoted scalar at line 4 column 4",
		"x:\n\t- a":                        "found character that cannot start any token at line 5 column 1, while scanning for the next token",
		"x: @foo":                          "found character that cannot start any token at line 4 column 4, while scanning for the next token",
		"x: *nope":                         "unknown anchor at line 4 column 4",
		"x: &a [*a]":                       "recursion limit exceeded at line 4 column 4",
		"x: 1\nx: 2":                       "duplicate entry with key \"x\" at line 2 column 1",
		"version: {a: 1, a: 2}":            "version: duplicate entry with key \"a\" at line 4 column 10",
		"version: 12345678901234567890123": "version: invalid type: integer `12345678901234567890123` as u128, expected any YAML value at line 4 column 10",
		"version: !!int no":                "version: invalid value: string \"no\", expected an integer at line 4 column 10",
		"x: \"\\u12\"":                     "did not find expected hexadecimal number at line 4 column 7, while parsing a quoted scalar at line 4 column 4",
		"x: 1\n...\ny: 2":                  "deserializing from YAML containing more than one document is not supported",
		"x: 1\nx: 2\ny: [":                 "duplicate entry with key \"x\" at line 2 column 1",
		"x: @\n#" + strings.Repeat("y", 1000) + "\a":  "control characters are not allowed at position 1030",
		"x: @\n#" + strings.Repeat("y", 20000) + "\a": "found character that cannot start any token at line 4 column 4, while scanning for the next token",
		"x: a\u0007b": "control characters are not allowed at position 28",
	} {
		want = "Parse error: Invalid YAML in frontmatter: " + want
		if _, err := ParseSkillMD(yamlHead + lines + "\n---\n"); err == nil || err.Error() != want {
			t.Errorf("%q:\ngot  %v\nwant %s", lines, err, want)
		}
	}
}

func TestValidateNonUTF8(t *testing.T) {
	dir := filepath.Join(tree(t, map[string]string{"ab/SKILL.md": "---\nname: ab\ndescription: a long description\n---\n\xff\n"}), "ab")
	want := []string{"Failed to read SKILL.md: stream did not contain valid UTF-8"}
	if got := Validate(dir); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestPackOntoAFile(t *testing.T) {
	dir := testSkillDir(t, "ab")
	err := Pack(dir, filepath.Join(dir, "SKILL.md", "x.skill"))
	want := "IO error: File exists (os error 17)"
	if os.PathSeparator == '/' && (err == nil || err.Error() != want) {
		t.Errorf("%v", err)
	}
}

// model.rs test_skill_has_resources.
func TestSkillHasResources(t *testing.T) {
	s := New("test", "desc")
	if s.HasResources() {
		t.Error("an empty skill has resources")
	}
	s.Scripts = append(s.Scripts, "test.sh")
	if !s.HasResources() || !slices.Equal(s.AllResources(), []string{"test.sh"}) {
		t.Errorf("%v", s.AllResources())
	}
}
