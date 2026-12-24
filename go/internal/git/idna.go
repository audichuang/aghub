package git

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// domainToASCII is UTS #46 ToASCII as the WHATWG URL parser applies it.
//
// shortcut: the mapping covers case, full-width forms, ideographic dots and
// ignored code points, with no NFC, bidi or joiner checks (those need Unicode
// tables outside the standard library); revisit if such hosts ever matter.
func domainToASCII(domain string) (string, error) {
	if !utf8.ValidString(domain) {
		return "", errIDNA
	}
	var mapped strings.Builder
	for _, r := range domain {
		switch {
		case r == '\u3002' || r == '\uff0e' || r == '\uff61':
			r = '.'
		case r >= '\uff01' && r <= '\uff5e':
			r -= 0xfee0
		case r == '\u00ad' || r == '\u200b' || r == '\u2060' || r == '\ufeff' || r >= '\ufe00' && r <= '\ufe0f':
			continue
		}
		if r <= 0x20 || r == 0x7f || r == utf8.RuneError || strings.ContainsRune("#%/:<>?@[\\]^|", r) ||
			r >= utf8.RuneSelf && (unicode.IsControl(r) || unicode.IsSpace(r)) {
			return "", errIDNA
		}
		mapped.WriteRune(unicode.ToLower(r))
	}
	labels := strings.Split(mapped.String(), ".")
	for i, label := range labels {
		if rest, ok := strings.CutPrefix(label, "xn--"); ok {
			if decoded, ok := punycodeDecode(rest); !ok || isASCII(string(decoded)) || !validLabel(decoded) {
				return "", errIDNA
			}
		} else if !isASCII(label) {
			if !validLabel([]rune(label)) {
				return "", errIDNA
			}
			labels[i] = "xn--" + punycodeEncode([]rune(label))
		}
	}
	return strings.Join(labels, "."), nil
}

// validLabel reports whether a decoded label holds only code points UTS #46
// keeps as they are.
func validLabel(label []rune) bool {
	for i, r := range label {
		switch {
		case i == 0 && unicode.Is(unicode.M, r):
			return false
		case r == '\u200c' || r == '\u200d' || r < utf8.RuneSelf:
		case !unicode.IsGraphic(r) || unicode.IsSpace(r) || unicode.ToLower(r) != r || r == utf8.RuneError ||
			r == '\u3002' || r >= '\uff01' && r <= '\uff61' || r >= '\ufe00' && r <= '\ufe0f':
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
	if i := strings.LastIndexByte(input, '-'); i >= 0 {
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
			i += digit * weight
			t := punyThreshold(k, bias)
			if i > unicode.MaxRune*64 || weight > unicode.MaxRune*64 {
				return nil, false
			}
			if digit < t {
				break
			}
			weight *= punyBase - t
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
