package git

import (
	"bufio"
	"encoding/json"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

var driveLike = regexp.MustCompile(`(^|[:/])[A-Za-z]:`)

// testdata/rust_oracle.jsonl holds inputs and what crates/git itself returned
// for them: [input, resolve, has_credentials, strip, redact_source,
// redact_url, normalize_repo_source, normalize_tfs, inject("u@x", "p:/%41 ^|")].
func TestRustOracleParity(t *testing.T) {
	f, err := os.Open("testdata/rust_oracle.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	names := []string{"resolve", "has_credentials", "strip", "redact_source", "redact_url", "normalize", "tfs", "inject"}
	lines := bufio.NewScanner(f)
	rows := 0
	for ; lines.Scan(); rows++ {
		var row []string
		if err := json.Unmarshal(lines.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		in := row[0]
		// The fixture comes from unix: Rust's path and drive-letter rules
		// differ on Windows for these.
		if runtime.GOOS == "windows" && (strings.Contains(in, `\`) || driveLike.MatchString(in)) {
			continue
		}
		var resolved []string
		if r, err := ResolveRemoteSource(in); err == nil {
			resolved = []string{"ok", r.Source, string(r.SourceType), r.SourceURL, r.CloneURL, r.Host}
		} else {
			resolved = []string{"err", err.Error()}
		}
		injected, err := InjectCredentials(in, Credentials{Username: "u@x", Password: "p:/%41 ^|"})
		if err != nil {
			injected = err.Error()
		}
		normalized, ok := NormalizeRepoSourceFromURL(in)
		if !ok {
			normalized = "<none>"
		}
		got := []string{strings.Join(resolved, "\x1f"), strconv.FormatBool(SourceHasCredentials(in)), StripSourceCredentials(in),
			RedactSourceCredentials(in), RedactURLUserinfo(in), normalized, NormalizeTFSCloneURL(in), injected}
		for i, want := range row[1:] {
			if got[i] != want {
				t.Errorf("%s(%q) = %q, Rust %q", names[i], in, got[i], want)
			}
		}
	}
	if err := lines.Err(); err != nil || rows < 300 {
		t.Fatalf("read %d rows: %v", rows, err)
	}
}

// Shapes the random corpus does not reach, with the Rust results.
func TestResolveURLShapes(t *testing.T) {
	for _, c := range []struct{ in, source, url, host string }{
		{"https://github.com/o/r^{}", "o/r%5E%7B%7D", "https://github.com/o/r%5E%7B%7D", "github.com"},
		{"https://host/o/r^", "o/r%5E", "https://host/o/r%5E", "host"},
		{"https://Bücher.de/o/r", "o/r", "https://xn--bcher-kva.de/o/r", "xn--bcher-kva.de"},
		{"https://CAFE\u0301.de/o/r", "o/r", "https://xn--caf-dma.de/o/r", "xn--caf-dma.de"},
		{"https://\uff21\u00adß\u3002de/o/r", "o/r", "https://xn--a-qfa.de/o/r", "xn--a-qfa.de"},
		{"ssh://[::1]/o/r", "o/r", "ssh://::1/o/r", "::1"},
		{"[::1]:o/r", "o/r", "[::1]:o/r", "::1"},
		{"ssh://git@host:0443/o/r", "o/r", "ssh://git@host:443/o/r", "host"},
		{"git://host:/o/r", "o/r", "git://host%3A/o/r", "host:"},
		{"ftp://C", "ftp://C", "ftp://c", "c"},
		{"file://u@1.2.3.4", "file:/u@1.2.3.4", "https://github.com/file:/u@1.2.3.4.git", "github.com"},
	} {
		r, err := ResolveRemoteSource(c.in)
		if err != nil || r.Source != c.source || r.SourceURL != c.url || r.Host != c.host {
			t.Errorf("ResolveRemoteSource(%q) = %q %q %q %v", c.in, r.Source, r.SourceURL, r.Host, err)
		}
	}
	if _, err := ResolveRemoteSource("ssh://git@host/o/%"); err == nil {
		t.Error("a broken escape in an ssh URL must be rejected")
	}
	// Punycode round trip against RFC 3492's published form.
	if got := punycodeEncode([]rune("bücher")); got != "bcher-kva" {
		t.Errorf("punycodeEncode = %q", got)
	}
	if got, ok := punycodeDecode("bcher-kva"); !ok || string(got) != "bücher" {
		t.Errorf("punycodeDecode = %q %v", string(got), ok)
	}
}
