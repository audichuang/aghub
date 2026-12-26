package subagent

import "testing"

// Byte for byte what aghub-cli 2.44.3 writes back for YAML that libyaml lays
// out differently from the Go library.
func TestRenderKeepsLibyamlLayout(t *testing.T) {
	tagged := "---\nx: !t v\ny: !t [1]\n---\nb"
	for _, c := range []struct{ in, want string }{
		{"---\nu: \"é\\u2028z\"\n---\nb", "---\nname: a\nu: 'é\u2028  z'\n---\nb"},
		{"---\n? \"multi\\nline\"\n: v\n---\nb", "---\nname: a\n? |-\n  multi\n  line\n: v\n---\nb"},
		// A tag fails the whole frontmatter, so the file is all instruction.
		{tagged, "---\nname: a\n---\n" + tagged},
	} {
		if got := render(t, Parse(c.in, "a")); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
	// serde_yaml reads these and cannot write them.
	for _, in := range []string{"k: {? {a: 1} : b}", "k: [{? {a: 1} : b}]"} {
		_, err := Render(Parse("---\n"+in+"\n---\nb", "a"))
		if err == nil || err.Error() != "Invalid configuration: YAML error: expected SCALAR, SEQUENCE-START, MAPPING-START, or ALIAS" {
			t.Errorf("%q: %v", in, err)
		}
	}
}
