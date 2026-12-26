package inference

import (
	"testing"
	"time"
)

func TestStatements(t *testing.T) {
	for script, want := range map[string]int{
		"SELECT 1": 1, "": 0, "PRAGMA a = 1; PRAGMA b = 2; ": 2,
		"CREATE TRIGGER t AFTER UPDATE ON x\nBEGIN\n\tSELECT 1;\n\tSELECT 2;\nEND;\n\nSELECT 3;\n": 2,
	} {
		if got := statements(script); len(got) != want {
			t.Errorf("%q: %q", script, got)
		}
	}
}

// Expected values are what the Rust build prints.
func TestElapsed(t *testing.T) {
	for d, want := range map[time.Duration][2]string{
		750:                   {"750ns", "7.5e-7"},
		10 * time.Microsecond: {"10µs", "1e-5"},
		99999:                 {"99.999µs", "9.9999e-5"},
		503750:                {"503.75µs", "0.00050375"},
		time.Second:           {"1s", "1.0"},
		5304278417:            {"5.304278417s", "5.304278417"},
		65 * time.Second:      {"65s", "65.0"},
	} {
		if got := [2]string{rustDuration(d), rustSeconds(d)}; got != want {
			t.Errorf("%d: %q, want %q", d, got, want)
		}
	}
}
