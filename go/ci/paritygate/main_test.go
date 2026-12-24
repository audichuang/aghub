package main

import (
	"io"
	"os"
	"slices"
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
		results := map[string]string{}
		if err := collect(strings.NewReader(c.events), io.Discard, results); err != nil {
			t.Fatal(err)
		}
		if _, err := judge(results, allowed, true); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok = %t", c.name, err, c.ok)
		}
	}
	if _, err := parseAllow("linux internal/parity TestB", "linux"); err == nil {
		t.Error("an entry without a reason was accepted")
	}
}

// The proof that sharding lost nothing has to be able to fail.
func TestMerge(t *testing.T) {
	const pkg, parity = "m/go/internal/git", "m/go/internal/parity"
	shard := func(env string, i int, results map[string]string) record {
		return record{Env: env, Shard: "s", Index: i, Of: 2, Tests: []string{"TestA", "TestB"}, Packages: []string{pkg}, Results: results}
	}
	one := map[string]string{parity + " TestA": "pass", parity + " TestA/x": "pass", parity: "pass"}
	two := map[string]string{parity + " TestB": "pass", pkg: "pass"}
	// Both shards name the parity package itself; only tests and other packages
	// must be unique.
	delete(one, parity)
	good := []record{shard("a", 1, one), shard("a", 2, two)}
	if _, err := merge(good, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	for name, records := range map[string][]record{
		"a shard is missing":    {shard("a", 1, one)},
		"a test ran twice":      {shard("a", 1, one), shard("a", 2, map[string]string{parity + " TestA/x": "pass", parity + " TestB": "pass", pkg: "pass"})},
		"a test ran nowhere":    {shard("a", 1, one), shard("a", 2, map[string]string{pkg: "pass"})},
		"a package ran nowhere": {shard("a", 1, one), shard("a", 2, map[string]string{parity + " TestB": "pass"})},
		"environments differ": {shard("a", 1, one), shard("a", 2, two),
			shard("b", 1, map[string]string{parity + " TestA": "pass"}), shard("b", 2, two)},
	} {
		if _, err := merge(records, []string{"a", "b"}[:1+len(records)/4]); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := merge(good, []string{"a", "b"}); err == nil {
		t.Error("a whole environment missing was accepted")
	}
}

func TestSplit(t *testing.T) {
	units := []string{"TestPlugins", "TestCases", "TestX", "m/go/internal/git", "TestY"}
	var seen []string
	for _, shard := range split(units, 3) {
		seen = append(seen, shard...)
	}
	slices.Sort(seen)
	slices.Sort(units)
	if !slices.Equal(seen, units) {
		t.Errorf("split lost or repeated a unit: %v", seen)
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
