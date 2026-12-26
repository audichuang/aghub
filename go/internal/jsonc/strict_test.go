package jsonc

import (
	"encoding/json"
	"strings"
	"testing"
)

// serde_json 1.0.157's words and positions; its reading into a struct is pinned
// by the lock and agents.json tests. Unlike serde's, no error names the value.
func TestDecode(t *testing.T) {
	list := &Type{Kind: List}
	pair := &Type{Kind: Struct, Name: "Pair", Fields: []Field{
		{Name: "a", Type: &Type{Kind: U64, Optional: true}}, {Name: "b", Type: &Type{Kind: Bool, Optional: true}},
	}}
	for _, c := range []struct {
		in   string
		t    *Type
		want string
	}{
		{`{"b":1.50,"a":[-0,1E5,1e30,18446744073709551615,18446744073709551616],"b":2}`, nil,
			`{"b":2,"a":[-0.0,100000.0,1e+30,18446744073709551615,1.8446744073709552e+19]}`},
		{"[\"ab\xffcd\"]", nil, "invalid unicode code point at line 1 column 5"},
		{`["\ud800"]`, nil, "unexpected end of hex escape at line 1 column 9"},
		{`{"a":1,}`, nil, "trailing comma at line 1 column 8"},
		{`[1e999]`, nil, "number out of range at line 1 column 6"},
		{strings.Repeat("[", 5_000_000), nil, "recursion limit exceeded at line 1 column 128"},
		{" {}", list, "invalid type: map, expected a sequence at line 1 column 1"},
		{"\"\u200b\"", list, "invalid type: string, expected a sequence at line 1 column 5"},
		{`[1,true]`, pair, `{"a":1,"b":true}`},
		{`{"b":false,"x":"\ud800"}`, pair, `{"b":false}`},
		{`{"a":-1}`, pair, "invalid value: integer, expected u64 at line 1 column 7"},
		{`{"a":1.0}`, pair, "invalid type: floating point, expected u64 at line 1 column 8"},
	} {
		v, err := Decode([]byte(c.in), c.t)
		text, _ := json.Marshal(v)
		got := string(text)
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%.40q: %s, want %s", c.in, got, c.want)
		}
	}
}
