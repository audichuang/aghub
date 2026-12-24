package git

import (
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// The input limits the idna crate shares with ICU4C.
const maxPunycodeDecode, maxPunycodeEncode = 2000, 1000

// domainToASCII is UTS #46 ToASCII as the WHATWG URL parser applies it: no
// hyphen, length or STD3 checks, but the bidi and joiner rules.
func domainToASCII(domain string) (string, error) {
	if !utf8.ValidString(domain) {
		return "", errIDNA
	}
	// Ordinary hosts do not pay for loading the Unicode data.
	if lower := strings.ToLower(domain); isASCII(domain) && !strings.Contains(lower, "xn--") {
		if strings.ContainsFunc(lower, forbiddenInDomain) {
			return "", errIDNA
		}
		return lower, nil
	}
	var mapped strings.Builder
	for _, r := range domain {
		s, ok := unidata.IDNAMap(r)
		if !ok {
			return "", errIDNA
		}
		mapped.WriteString(s)
	}
	// Only the form after normalizing counts: "\u226f" may be ">" plus a mark.
	normalized := unidata.NFKC(mapped.String())
	if strings.ContainsFunc(normalized, forbiddenInDomain) {
		return "", errIDNA
	}
	labels := strings.Split(normalized, ".")
	decoded := make([][]rune, len(labels))
	for i, label := range labels {
		rest, punycode := strings.CutPrefix(label, "xn--")
		if punycode {
			var ok bool
			if len(rest) > maxPunycodeDecode || !isASCII(rest) || rest == "" || strings.HasSuffix(rest, "-") {
				return "", errIDNA
			}
			if decoded[i], ok = punycodeDecode(rest); !ok || !validDecoded(decoded[i]) {
				return "", errIDNA
			}
		} else {
			decoded[i] = []rune(label)
		}
		if punycode || !isASCII(label) {
			if !validLabel(decoded[i]) {
				return "", errIDNA
			}
			if !punycode {
				labels[i] = "xn--" + punycodeEncode(decoded[i])
			}
		}
	}
	if !validBidi(decoded) {
		return "", errIDNA
	}
	return strings.Join(labels, "."), nil
}

func forbiddenInDomain(r rune) bool {
	return r <= ' ' || r == 0x7f || strings.ContainsRune("%#/:<>?@[\\]^|", r)
}

// validDecoded reports whether mapping and normalizing a decoded label again
// changes nothing.
func validDecoded(label []rune) bool {
	return !slices.ContainsFunc(label, func(r rune) bool { return !unidata.IDNAValid(r) }) &&
		unidata.NFKC(string(label)) == string(label)
}

// validLabel is the UTS #46 validity check of a non-ASCII label after mapping.
func validLabel(label []rune) bool {
	if len(label) > maxPunycodeEncode || unidata.IsMark(label[0]) {
		return false
	}
	for i, r := range label {
		if r != '\u200c' && r != '\u200d' || i > 0 && unidata.IsVirama(label[i-1]) {
			continue
		}
		before := slices.Clone(label[:i])
		slices.Reverse(before)
		if r == '\u200d' || !joins(before, unidata.JoinLeft) || !joins(label[i+1:], unidata.JoinRight) {
			return false
		}
	}
	return true
}

// joins reports whether the first non-transparent rune joins on side.
func joins(runes []rune, side unidata.JoiningType) bool {
	for _, r := range runes {
		if t := unidata.Joining(r); t != unidata.JoinTransparent {
			return t == side || t == unidata.JoinDual
		}
	}
	return false
}

// validBidi applies RFC 5893 to every label once one has a right-to-left rune.
func validBidi(labels [][]rune) bool {
	const (
		rtl    = 1<<unidata.BidiR | 1<<unidata.BidiAL
		arabic = 1 << unidata.BidiAN
		digit  = 1 << unidata.BidiEN
		middle = digit | 1<<unidata.BidiES | 1<<unidata.BidiCS | 1<<unidata.BidiET | 1<<unidata.BidiON |
			1<<unidata.BidiBN | 1<<unidata.BidiNSM
		ltr = 1 << unidata.BidiL
	)
	in := func(r rune, mask int) bool { return 1<<unidata.Bidi(r)&mask != 0 }
	if !slices.ContainsFunc(labels, func(label []rune) bool {
		return slices.ContainsFunc(label, func(r rune) bool { return in(r, rtl|arabic) })
	}) {
		return true
	}
	for _, label := range labels {
		if len(label) == 0 {
			continue
		}
		allowed, last := ltr|middle, ltr|digit
		if in(label[0], rtl) {
			allowed, last = rtl|arabic|middle, rtl|arabic|digit
		} else if !in(label[0], ltr) {
			return false
		}
		rest := label[1:]
		for len(rest) > 0 && unidata.Bidi(rest[len(rest)-1]) == unidata.BidiNSM {
			rest = rest[:len(rest)-1]
		}
		seen := 0
		for _, r := range rest {
			if !in(r, allowed) {
				return false
			}
			seen |= 1 << unidata.Bidi(r)
		}
		if len(rest) > 0 && !in(rest[len(rest)-1], last) || allowed&rtl != 0 && seen&arabic != 0 && seen&digit != 0 {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= utf8.RuneSelf }) < 0
}

// RFC 3492.
const punyBase, punyTMin, punyTMax = 36, 1, 26

func punyAdapt(delta, points int, first bool) int {
	if first {
		delta /= 700
	} else {
		delta /= 2
	}
	delta += delta / points
	k := 0
	for delta > (punyBase-punyTMin)*punyTMax/2 {
		delta /= punyBase - punyTMin
		k += punyBase
	}
	return k + (punyBase-punyTMin+1)*delta/(delta+38)
}

func punyThreshold(k, bias int) int { return max(punyTMin, min(punyTMax, k-bias)) }

func punycodeEncode(input []rune) string {
	const digits = "abcdefghijklmnopqrstuvwxyz0123456789"
	var out strings.Builder
	for _, r := range input {
		if r < utf8.RuneSelf {
			out.WriteRune(r)
		}
	}
	basic := out.Len()
	if basic > 0 {
		out.WriteByte('-')
	}
	n, delta, bias := rune(128), 0, 72
	for done := basic; done < len(input); {
		next := rune(unicode.MaxRune)
		for _, r := range input {
			if r >= n && r < next {
				next = r
			}
		}
		delta += int(next-n) * (done + 1)
		n = next
		for _, r := range input {
			if r < n {
				delta++
			}
			if r != n {
				continue
			}
			q := delta
			for k := punyBase; ; k += punyBase {
				t := punyThreshold(k, bias)
				if q < t {
					break
				}
				out.WriteByte(digits[t+(q-t)%(punyBase-t)])
				q = (q - t) / (punyBase - t)
			}
			out.WriteByte(digits[q])
			bias = punyAdapt(delta, done+1, done == basic)
			delta = 0
			done++
		}
		delta++
		n++
	}
	return out.String()
}

func punycodeDecode(input string) ([]rune, bool) {
	var out []rune
	if i := strings.LastIndexByte(input, '-'); i > 0 {
		out, input = []rune(input[:i]), input[i+1:]
	}
	n, i, bias := 128, 0, 72
	for pos := 0; pos < len(input); {
		old, weight := i, 1
		for k := punyBase; ; k += punyBase {
			if pos >= len(input) {
				return nil, false
			}
			c := input[pos]
			pos++
			var digit int
			switch {
			case '0' <= c && c <= '9':
				digit = int(c-'0') + 26
			case isAlpha(c):
				digit = int(c | 0x20 - 'a')
			default:
				return nil, false
			}
			// The Rust decoder counts in u32 and fails on overflow.
			if i += digit * weight; i > math.MaxUint32 {
				return nil, false
			}
			t := punyThreshold(k, bias)
			if digit < t {
				break
			}
			if weight *= punyBase - t; weight > math.MaxUint32 {
				return nil, false
			}
		}
		points := len(out) + 1
		bias = punyAdapt(i-old, points, old == 0)
		n += i / points
		i %= points
		if n > unicode.MaxRune || !utf8.ValidRune(rune(n)) {
			return nil, false
		}
		out = append(out[:i], append([]rune{rune(n)}, out[i:]...)...)
		i++
	}
	return out, true
}
