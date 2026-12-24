package main

import (
	"io"
	"strings"
	"testing"
)

func TestGate(t *testing.T) {
	ev := func(action, test string) string {
		return `{"Action":"` + action + `","Package":"example.com/m/internal/parity","Test":"` + test + `"}` + "\n"
	}
	cases := []struct {
		name, events, allow string
		ok                  bool
	}{
		{"executed", ev("pass", "TestA/x") + ev("pass", "TestA"), "", true},
		{"nothing ran", "", "", false},
		{"other package only", `{"Action":"pass","Package":"example.com/m/other","Test":"TestA"}`, "", false},
		{"only a parent of skips", ev("skip", "TestA/x") + ev("pass", "TestA"), "TestA/x # why", false},
		{"skip", ev("pass", "TestA") + ev("skip", "TestB"), "", false},
		{"allowed skip", ev("pass", "TestA") + ev("skip", "TestB"), "# c\nTestB # why\n", true},
	}
	for _, c := range cases {
		allowed, err := parseAllow(c.allow)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gate(strings.NewReader(c.events), io.Discard, allowed); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok = %t", c.name, err, c.ok)
		}
	}
	if _, err := parseAllow("TestB"); err == nil {
		t.Error("an entry without a reason was accepted")
	}
}
