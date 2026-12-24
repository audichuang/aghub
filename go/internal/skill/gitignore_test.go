package skill

import "testing"

// The glob forms follow globset, which the ignore crate compiles lines with.
func TestIgnoreGlobs(t *testing.T) {
	for _, c := range []struct {
		line, path string
		want       bool
	}{
		{"{node_modules,target}", "a/target", true},
		{"{node_modules,target}", "a/src", false},
		{"a{b,{c,d}}e", "ade", true},
		{"a{,b}", "a", false}, // empty branches are dropped, not optional
		{"a{,b}", "ab", true},
		{"a,b", "a,b", true},
		{"a}", "a}", false}, // unopened: the line is rejected
		{"{a", "{a", false}, // unclosed: rejected too
		{`\{a`, "{a", true},
		{"[!ab]x", "cx", true},
		{"[^ab]x", "ax", false},
		{"[]]x", "]x", true},
		{"[a-c-]", "-", true},
		{"[z-a]", "z", false},
		{"a[b", "a[b", true},
		{"*.HTML", "foo.html", false},
		{"/foo", "a/foo", false},
		{"**/foo", "a/foo", true},
		{"foo/**", "foo/x/y", true},
		{"foo/**", "foo", false},
	} {
		p, ok := compilePattern(c.line)
		if got := ok && p.re.MatchString(c.path); got != c.want {
			t.Errorf("%q on %q = %v, want %v", c.line, c.path, got, c.want)
		}
	}
}
