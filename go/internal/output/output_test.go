package output

import (
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

func TestMarshalMatchesSerde(t *testing.T) {
	// Written with serde_json's escaping rules: no HTML escapes, raw U+2028,
	// and a literal backslash-u2028 in the input stays escaped.
	got, err := Marshal(struct {
		B string   `json:"b"`
		A []string `json:"a"`
	}{"<&>\u2028\b\x01\x7f \\u2028", []string{}})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"b\": \"<&>\u2028\\b\\u0001\x7f \\\\u2028\",\n  \"a\": []\n}"
	if string(got) != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// A MarshalJSON result is embedded as it is, so it must follow the same rules.
func TestMarshalMcpServer(t *testing.T) {
	got, err := Marshal(model.McpServer{Name: "a&b<c>", Enabled: true, Transport: model.McpTransport{
		Type: model.Stdio, Command: "sh", Args: []string{"-c", "a && b > <x>\u2028"}, Env: map[string]string{"K&": "<v>"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"name\": \"a&b<c>\",\n  \"enabled\": true,\n  \"transport\": {\n    \"type\": \"stdio\",\n    \"command\": \"sh\",\n" +
		"    \"args\": [\n      \"-c\",\n      \"a && b > <x>\u2028\"\n    ],\n    \"env\": {\n      \"K&\": \"<v>\"\n    }\n  }\n}"
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Values observed in the oracle's tables.
func TestWidth(t *testing.T) {
	for s, want := range map[string]int{
		"ascii": 5, "中文目錄": 8, "a\u0301b": 2, "a\tb": 3, "x\u200by": 2, "e\u00adf": 2,
		"ｱｲ": 2, "Ａ": 2, "☰": 2, "\U0001F6D8": 2, "\u17d8": 3,
		"👨\u200d👩\u200d👧": 2, "🏳\ufe0f\u200d🌈": 2, "🏳\u200d🌈": 3, "❤\ufe0f\u200d🔥": 2,
		"👨\u200dx": 3, "中\u200d中": 4, "❤": 1, "❤\ufe0f": 2, "a\ufe0f": 1, "#\ufe0f\u20e3": 2,
		"⌚\ufe0e": 1, "👍🏽": 2, "☝🏽": 2, "x🏽": 3, "🇹🇼🇯": 3, "👩🏽\u200d💻": 2,
	} {
		if got := Width(s); got != want {
			t.Errorf("Width(%+q) = %d, want %d", s, got, want)
		}
	}
}

func TestTableMultilineAndWide(t *testing.T) {
	got := Table([][]string{{"A", "B"}, {"中\nx", "1"}})
	want := "┌────┬───┐\n│ A  │ B │\n├────┼───┤\n│ 中 │ 1 │\n│ x  │   │\n└────┴───┘"
	if got != want {
		t.Errorf("got:\n%s", got)
	}
}
