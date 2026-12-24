package inference

import (
	_ "embed"
	"strings"
	"sync"
	"unicode"
)

// Written by gen-pinyin.mjs from the React app's pinyin-pro.
//
//go:embed pinyin.txt
var pinyinTable string

var readings = sync.OnceValue(func() map[rune]string {
	m := map[rune]string{}
	for line := range strings.Lines(pinyinTable) {
		syllable, chars, _ := strings.Cut(strings.TrimSpace(line), " ")
		for _, c := range chars {
			m[c] = syllable
		}
	}
	return m
})

// latinSuggestion is makeLatinNameSuggestion: the letters a to z of a name,
// Chinese characters read in pinyin.
//
// shortcut: each character takes its usual reading; pinyin-pro also picks the
// reading a word calls for, so a few names with such characters differ.
func latinSuggestion(name string) string {
	var b strings.Builder
	for _, c := range name {
		if p, ok := readings()[c]; ok {
			b.WriteString(p)
			continue
		}
		if c = unicode.ToLower(c); c >= 'a' && c <= 'z' {
			b.WriteRune(c)
		}
	}
	return b.String()
}
