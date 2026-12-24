package inference

import (
	_ "embed"
	"strings"
	"sync"
)

// Both written by gen-pinyin.mjs from the React app's pinyin-pro.
var (
	//go:embed pinyin.txt
	pinyinChars string
	//go:embed pinyin-words.txt
	pinyinWords string
)

type word struct {
	latin       string
	probability float64
}

var dictionary = sync.OnceValues(func() (chars map[rune]string, words map[string]word) {
	chars, words = map[rune]string{}, map[string]word{}
	for line := range strings.Lines(pinyinChars) {
		syllable, rest, _ := strings.Cut(strings.TrimRight(line, "\n"), " ")
		for _, c := range rest {
			chars[c] = syllable
		}
	}
	for line := range strings.Lines(pinyinWords) {
		f := strings.Fields(line)
		w := word{f[1], 2e-8}
		if len(f) > 2 {
			w.probability = 1e-12
		}
		words[f[0]] = w
	}
	return chars, words
})

// The longest word of pinyin-pro's dictionaries.
const longestWord = 5

// cut is the best way found to read a name from one character on.
type cut struct {
	probability   float64
	decimal, next int // next is where the following word begins
	size          int // of the word that begins here, 0 for none
}

// words are where pinyin-pro reads characters together, as start to length:
// the split into words with the highest probability (max-probability.mjs).
func words(name []rune) map[int]int {
	_, dict := dictionary()
	n := len(name)
	best := make([]cut, n+1)
	best[n] = cut{probability: 1, next: n}
	offer := func(at int, c cut) {
		// A product too small for a float is scaled up and counted.
		if c.probability < 1e-300 {
			c.probability *= 1e300
			c.decimal++
		}
		old := best[at]
		if old.probability != 0 && (old.decimal < c.decimal || old.decimal == c.decimal && old.probability > c.probability) {
			return
		}
		best[at] = c
	}
	for i := n - 1; i >= 0; i-- {
		after := best[i+1]
		next := i + 1
		if after.size == 0 {
			next = after.next
		}
		for size := 2; size <= min(longestWord, i+1); size++ {
			if w, ok := dict[string(name[i+1-size:i+1])]; ok {
				offer(i+1-size, cut{w.probability * after.probability, after.decimal, next, size})
			}
		}
		// An unread character starts the count over, as pinyin-pro does.
		offer(i, cut{probability: 1e-13 * after.probability, next: next})
	}
	found := map[int]int{}
	for i := 0; i < n; i = best[i].next {
		if best[i].size > 0 {
			found[i] = best[i].size
		}
	}
	return found
}

// latinSuggestion is makeLatinNameSuggestion: the letters a to z of a name,
// Chinese characters read in pinyin.
func latinSuggestion(name string) string {
	chars, dict := dictionary()
	// The accented letters in the table are not Chinese.
	chinese := func(c rune) bool { return c >= 0x2e80 && c != '々' && chars[c] != "" }
	runes := []rune(name)
	together := words(runes)
	var b strings.Builder
	for i := 0; i < len(runes); i++ {
		if size := together[i]; size > 0 {
			b.WriteString(dict[string(runes[i:i+size])].latin)
			i += size - 1
			continue
		}
		switch c := runes[i]; {
		case c == '了' && i > 0 && chinese(runes[i-1]):
			b.WriteString("le")
		case c == '々' && i > 0 && runes[i-1] == '了':
			b.WriteString("le")
		case c == '々' && i > 0 && chinese(runes[i-1]):
			b.WriteString(chars[runes[i-1]])
		case c == '々':
			b.WriteString("tong")
		case c >= 'a' && c <= 'z':
			b.WriteRune(c)
		case c >= 'A' && c <= 'Z':
			b.WriteRune(c - 'A' + 'a')
		default:
			b.WriteString(chars[c])
		}
	}
	return b.String()
}
