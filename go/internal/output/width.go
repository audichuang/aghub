package output

import (
	"slices"
	"unicode"
)

func inRanges(ranges [][2]rune, r rune) bool {
	_, found := slices.BinarySearchFunc(ranges, r, func(span [2]rune, r rune) int {
		switch {
		case span[1] < r:
			return -1
		case span[0] > r:
			return 1
		}
		return 0
	})
	return found
}

func runeWidth(r rune) int {
	switch {
	case r == 0x17D8:
		return 3
	case inRanges(zeroWidth, r):
		return 0
	case inRanges(wideWidth, r):
		return 2
	}
	return 1
}

// isEmoji approximates the Unicode Emoji property.
func isEmoji(r rune) bool {
	switch {
	case r == '#' || r == '*' || (r >= '0' && r <= '9'):
		return true
	case r == 0xA9 || r == 0xAE || r == 0x203C || r == 0x2049:
		return true
	case r >= 0x2100 && r <= 0x32FF:
		return unicode.Is(unicode.S, r)
	}
	return r >= 0x1F000 && r <= 0x1FAFF
}

// Width is the terminal width of one line, matching what tabled computes:
// emoji sequences (VS15/VS16, skin tones, ZWJ) count as one glyph.
//
// shortcut: unicode-width's script ligatures (Arabic lam-alef, Hebrew, Lisu
// tones) are counted per code point; add them if such text ever reaches a table.
func Width(s string) int {
	total := 0
	prev := rune(0)
	wide := false   // the glyph so far renders as a 2-column emoji
	joined := false // inside the tail of a ZWJ sequence, which adds nothing
	for _, r := range s {
		switch {
		case r == 0xFE0F && isEmoji(prev):
			if !joined && runeWidth(prev) == 1 {
				total++
			}
			wide = true
		case r == 0xFE0E && wide && runeWidth(prev) == 2:
			total--
			wide = false
		case r >= 0x1F3FB && r <= 0x1F3FF && isEmoji(prev) && prev > 0x2000:
			if !joined {
				total += 2 - runeWidth(prev)
			}
			wide = true
		case r == 0x200D:
			prev = r
			continue
		case prev == 0x200D && wide && isEmoji(r):
			joined = true
			wide = runeWidth(r) == 2
		default:
			total += runeWidth(r)
			joined = false
			wide = isEmoji(r) && runeWidth(r) == 2
		}
		prev = r
	}
	return total
}
