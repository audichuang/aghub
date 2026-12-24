package platform

import (
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/store"
)

func logNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestLogLines(t *testing.T) {
	a, _ := standIn(t, "linux")
	Prepare(store.LogConfig{MaxFileSizeMB: 1, MaxArchives: 1}, nil)
	log.Print("from package log")
	slog.Warn("careful", "error", "x")
	slog.Debug("not kept")
	b, err := os.ReadFile(filepath.Join(a.logs, "aghub.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{
		"INFO [aghub] aghub desktop application setup started",
		"INFO [aghub] from package log",
		"WARN [aghub] careful error=x",
	}
	if len(lines) != len(want) {
		t.Fatalf("lines %q", lines)
	}
	for i, line := range lines {
		stamp, rest, _ := strings.Cut(line, " ")
		if _, err := time.Parse(time.RFC3339, stamp); err != nil || rest != want[i] {
			t.Errorf("line %q, want a time and %q", line, want[i])
		}
	}
}

func TestLogRotation(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"aghub_2020-01-01_00-00-00.log", "aghub_2020-01-02_00-00-00.log", "aghub_2020-01-03_00-00-00.log", "other.log"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
	l := &logFile{dir: dir, maxSize: 10, keep: 2, now: func() time.Time { return at }}
	if err := l.start(); err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if want := []string{"aghub.log", "aghub_2020-01-02_00-00-00.log", "aghub_2020-01-03_00-00-00.log", "other.log"}; !slices.Equal(logNames(t, dir), want) {
		t.Errorf("at start %q, want %q", logNames(t, dir), want)
	}
	// The third and the fifth line would pass the limit, in the same second.
	for _, line := range []string{"one1\n", "two2\n", "thr3\n", "fou4\n", "fiv5\n"} {
		if _, err := l.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{
		"aghub.log":                       "fiv5\n",
		"aghub_2026-01-02_03-04-05.log":   "one1\ntwo2\n",
		"aghub_2026-01-02_03-04-05_1.log": "thr3\nfou4\n",
	} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s holds %q, %v; want %q", name, b, err, want)
		}
	}
	if n := len(logNames(t, dir)); n != 4 {
		t.Errorf("%d files: %q", n, logNames(t, dir))
	}
}
