package plugins

import (
	"math"
	"strconv"
)

// language is the table the page speaks, which i18n.Table does not tell: the
// three of the app call a plugin differently.
func (v *view) language() string {
	switch v.e.T.T("plugins") {
	case "外掛":
		return "zh-Hant"
	case "插件":
		return "zh-Hans"
	}
	return "en"
}

type compactUnit struct {
	size float64
	name string
}

var compactUnits = map[string][]compactUnit{
	"en":      {{1e3, "K"}, {1e6, "M"}, {1e9, "B"}, {1e12, "T"}},
	"zh-Hant": {{1e4, "萬"}, {1e8, "億"}, {1e12, "兆"}},
	"zh-Hans": {{1e4, "万"}, {1e8, "亿"}, {1e12, "万亿"}},
}

// compactCount is Intl.NumberFormat's compact short notation of an install
// count in lang: two significant digits under 100, whole numbers above.
func compactCount(n int64, lang string) string {
	round := func(x float64) float64 {
		if x < 10 {
			return math.Floor(x*10+.5) / 10
		}
		return math.Floor(x + .5)
	}
	units := compactUnits[lang]
	at := -1
	for at+1 < len(units) && float64(n) >= units[at+1].size {
		at++
	}
	if at < 0 {
		return strconv.FormatInt(n, 10)
	}
	value := round(float64(n) / units[at].size)
	// 999950 is "1M", not "1000K".
	if at+1 < len(units) && value*units[at].size >= units[at+1].size {
		at++
		value = round(float64(n) / units[at].size)
	}
	return strconv.FormatFloat(value, 'f', -1, 64) + units[at].name
}
