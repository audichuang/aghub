package main

import (
	"io"
	"os"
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
		{"only a parent of skips", ev("skip", "TestA/x") + ev("pass", "TestA"), "linux internal/parity TestA/x # why", false},
		{"skip", ev("pass", "TestA") + ev("skip", "TestB"), "", false},
		{"allowed skip", ev("pass", "TestA") + ev("skip", "TestB"), "# c\nlinux internal/parity TestB # why\n", true},
		{"allowed but ran", ev("pass", "TestA") + ev("pass", "TestB"), "linux internal/parity TestB # why", false},
		{"allowed parent that ran", ev("skip", "TestB/x") + ev("pass", "TestB"), "linux internal/parity TestB # why\nlinux internal/parity TestB/x # why", false},
		{"ran here, allowed elsewhere", ev("pass", "TestA"), "windows internal/parity TestA # why", true},
		{"allowed on another OS", ev("pass", "TestA") + ev("skip", "TestB"), "windows internal/parity TestB # why", false},
		{"allowed in another package", ev("pass", "TestA") + ev("skip", "TestB"), "linux internal/git TestB # why", false},
		{"skip in another package", ev("pass", "TestA") + `{"Action":"skip","Package":"example.com/m/internal/git","Test":"TestB"}`, "", false},
		{"package without tests", ev("pass", "TestA") + `{"Action":"skip","Package":"example.com/m/internal/git"}`, "", true},
	}
	for _, c := range cases {
		allowed, err := parseAllow(c.allow, "linux")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gate(strings.NewReader(c.events), io.Discard, allowed); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok = %t", c.name, err, c.ok)
		}
	}
	if _, err := parseAllow("linux internal/parity TestB", "linux"); err == nil {
		t.Error("an entry without a reason was accepted")
	}
}

// CI is the only place that runs the gate, so a merge that leaves the list
// unreadable has to fail here first.
func TestAllowListParses(t *testing.T) {
	text, err := os.ReadFile("../parity-skips.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseAllow(string(text), "windows"); err != nil {
		t.Fatal(err)
	}
}
