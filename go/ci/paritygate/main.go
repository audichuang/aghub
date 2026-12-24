// Command paritygate runs `go test -json ./...` from the module root and fails
// when the tests fail, when internal/parity executed no case, or when it skipped
// one that ci/parity-skips.txt does not allow.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

const parityPackage = "/internal/parity"

type event struct{ Action, Package, Test, Output string }

// parseAllow reads "TestName # reason" lines; an entry without a reason is an error.
func parseAllow(text string) (map[string]bool, error) {
	allowed := map[string]bool{}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, rest, _ := strings.Cut(line, " ")
		reason, ok := strings.CutPrefix(strings.TrimSpace(rest), "#")
		if !ok || strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("allow list entry %q needs a `# reason`", name)
		}
		allowed[name] = true
	}
	return allowed, nil
}

// gate echoes the test output to log and judges the parity package's results.
func gate(events io.Reader, log io.Writer, allowed map[string]bool) (string, error) {
	results := map[string]string{}
	dec := json.NewDecoder(events)
	for {
		var e event
		if err := dec.Decode(&e); err == io.EOF {
			break
		} else if err != nil {
			return "", fmt.Errorf("reading go test -json: %w", err)
		}
		io.WriteString(log, e.Output)
		done := e.Action == "pass" || e.Action == "fail" || e.Action == "skip"
		if done && e.Test != "" && strings.HasSuffix(e.Package, parityPackage) {
			results[e.Test] = e.Action
		}
	}

	executed := 0
	var skipped, refused []string
	for name, action := range results {
		if action == "skip" {
			skipped = append(skipped, name)
			if !allowed[name] {
				refused = append(refused, name)
			}
			continue
		}
		// A parent of subtests is not a case of its own.
		leaf := true
		for other := range results {
			if strings.HasPrefix(other, name+"/") {
				leaf = false
				break
			}
		}
		if leaf {
			executed++
		}
	}
	slices.Sort(skipped)
	slices.Sort(refused)

	summary := fmt.Sprintf("### Parity\n\nexecuted cases: %d, skipped: %d\n", executed, len(skipped))
	for _, name := range skipped {
		summary += fmt.Sprintf("- skipped: `%s` (allowed: %t)\n", name, allowed[name])
	}
	if executed == 0 {
		return summary, errors.New("internal/parity executed no case")
	}
	if len(refused) > 0 {
		return summary, fmt.Errorf("skipped without an allow list entry: %s", strings.Join(refused, ", "))
	}
	return summary, nil
}

func run() error {
	text, err := os.ReadFile("ci/parity-skips.txt")
	if err != nil {
		return err
	}
	allowed, err := parseAllow(string(text))
	if err != nil {
		return err
	}
	// -count=1: a cached result would not have run against this oracle.
	cmd := exec.Command("go", "test", "-count=1", "-json", "./...")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	summary, gateErr := gate(stdout, os.Stdout, allowed)
	io.Copy(os.Stdout, stdout) // drain, so Wait cannot block after a decode error
	testErr := cmd.Wait()

	fmt.Println(summary)
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := f.WriteString(summary); err != nil {
			return err
		}
	}
	if testErr != nil {
		testErr = fmt.Errorf("go test: %w", testErr)
	}
	return errors.Join(testErr, gateErr)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "paritygate:", err)
		os.Exit(1)
	}
}
