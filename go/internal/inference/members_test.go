package inference

import "testing"

func TestEditMembers(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{`{"gone":1,"a":2,"gone":3,"b":4}`, `{"a":2,"b":4}`},
		{"\n{ \"a\" : 1.50 ,\r\n \"gone\": {\"x\":\"},\"} }\n", "\n{ \"a\" : 1.50 }\n"},
		{"{\n  \"go\\u006ee\": 1,\n  \"a\": 12345678901234567890123\n}", "{\n  \"a\": 12345678901234567890123\n}"},
		{"{\n  \"gone\": []\n}\n", "{}\n"},
	} {
		got, err := editMembers(c.text, func(name, value string) (string, bool) { return value, name != "gone" })
		if err != nil || got != c.want {
			t.Errorf("%q: got %q, %v, want %q", c.text, got, err, c.want)
		}
	}
}
