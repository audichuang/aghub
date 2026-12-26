package format

import "testing"

func TestTOMLDocumentKeepsLayout(t *testing.T) {
	for _, src := range []string{
		"",
		"a=1",
		"# head\n\n  a = 1   # tail\nb = 'x'\n\n[t]   # table\nc = [ 1,\n  2 ]\n# end\n",
		"[b.c]\nx = 1\n[a]\ny = 2\n[[arr]]\nz = 1\n[b]\nw = 3\n",
		"a.b.c = 1\na.d = { e = 2, f = \"\"\"\nm\"\"\" }\n\"q k\" . r = 1979-05-27T07:32:00Z\n",
	} {
		doc, err := ParseTOMLDocument(src)
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		want := src
		if src == "a=1" {
			want = "a=1\n"
		}
		if got := doc.String(); got != want {
			t.Errorf("round trip of %q = %q", src, got)
		}
	}
}
