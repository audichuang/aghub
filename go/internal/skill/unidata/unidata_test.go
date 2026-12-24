package unidata

import "testing"

// Characters newer than Go's own tables; expected values are Rust 1.100.1's.
func TestUnicode18(t *testing.T) {
	for in, want := range map[string]string{
		"\u1C89": "\u1C8A", "ABC": "abc", "İ": "i\u0307", "ΑΣ": "ας", "ΑΣ.Α": "ασ.α", "Σ": "σ", "Α\u0301Σ'": "α\u0301ς'", "ᾈ": "ᾀ", "Ⅷ": "ⅷ",
		"\u2126": "ω", "É": "é", "Ā": "ā", "ā": "ā", "日本": "日本",
	} {
		if got := Lower(in); got != want {
			t.Errorf("Lower(%q) = %q, want %q", in, got, want)
		}
	}
	for r, want := range map[rune]bool{0x105C0: true, 0x1C89: true, 'é': true, '٣': true, '½': true, 'Ⅷ': true, 0x0345: true, 0x0301: false,
		'-': false, '_': false, 'a': true, 'Z': true, '9': true, 0x0378: false, 0x10FFFF: false, 0x3FC3F: true, 0x3FC40: false} {
		if IsAlphanumeric(r) != want {
			t.Errorf("IsAlphanumeric(%U) = %v", r, !want)
		}
	}
	for in, want := range map[string]string{"ﬁ": "fi", "e\u0301": "é", "\u1100\u1161\u11A8": "각", "\U000107BB": "\u0287", "①": "1"} {
		if got := NFKC(in); got != want {
			t.Errorf("NFKC(%q) = %q, want %q", in, got, want)
		}
	}
}
