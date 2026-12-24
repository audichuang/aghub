// Package i18n reads the React app's locale tables as i18next does, for the
// parts the screens use: dotted keys, {{name}} placeholders and English as
// the fallback.
package i18n

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/assets"
)

// Table is one language's strings.
type Table struct{ own, fallback map[string]string }

// Load returns the table of a BCP 47 tag, chosen as src/lib/i18n.ts chooses.
func Load(tag string) Table {
	return Table{own: read(Language(tag)), fallback: read("en")}
}

// Language maps a system locale to one of the shipped tables.
func Language(tag string) string {
	tag, _, _ = strings.Cut(tag, ".") // $LANG carries an encoding
	lang, rest, _ := strings.Cut(strings.ReplaceAll(tag, "_", "-"), "-")
	if lang != "zh" {
		return "en"
	}
	for _, part := range strings.Split(rest, "-") {
		switch part {
		case "Hant":
			return "zh-Hant"
		case "Hans":
			return "zh-Hans"
		}
	}
	for _, part := range strings.Split(rest, "-") {
		switch part {
		case "TW", "HK", "MO":
			return "zh-Hant"
		}
	}
	return "zh-Hans"
}

// T returns the string of key with the {{name}} placeholders filled from the
// name, value pairs, or the key itself when no table has it, as i18next does.
func (t Table) T(key string, args ...any) string {
	s, ok := t.own[key]
	if !ok {
		if s, ok = t.fallback[key]; !ok {
			return key
		}
	}
	for i := 0; i+1 < len(args); i += 2 {
		s = strings.ReplaceAll(s, fmt.Sprintf("{{%v}}", args[i]), fmt.Sprint(args[i+1]))
	}
	return s
}

// Has reports that the table's own language has key, without the fallback.
func (t Table) Has(key string) bool {
	_, ok := t.own[key]
	return ok
}

// String is the unfilled string of key, "" when no table has it.
func (t Table) String(key string) string {
	if s, ok := t.own[key]; ok {
		return s
	}
	return t.fallback[key]
}

func read(lang string) map[string]string {
	b, err := assets.FS.ReadFile("locales/" + lang + ".json")
	if err != nil {
		panic(err) // embedded at build time
	}
	var nested map[string]any
	if err := json.Unmarshal(b, &nested); err != nil {
		panic(err)
	}
	flat := make(map[string]string, len(nested))
	flatten(flat, "", nested)
	return flat
}

func flatten(into map[string]string, prefix string, from map[string]any) {
	for k, v := range from {
		switch v := v.(type) {
		case string:
			into[prefix+k] = v
		case map[string]any:
			flatten(into, prefix+k+".", v)
		}
	}
}
