// Command paritygate runs `go test -json ./...` from the module root and fails
// when the tests fail, when internal/parity executed no case, when any test of
// any package skipped that ci/parity-skips.txt does not allow on this OS, or
// when the file allows one here that ran: a merge can bring a stale entry back.
// Its arguments go to go test, as in -skip; $AGHUB_CI_SKIPS names further kinds
// of skips ("windows-nosymlink") that apply besides the GOOS. $AGHUB_CI_PART
// splits the run over machines: "1/3" is a third of the tests of internal/parity,
// "rest" every other package.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

const parityPackage = "/internal/parity"

type event struct{ Action, Package, Test, Output string }

// parseAllow reads "os package TestName # reason" lines and returns the
// "package TestName" entries of kinds; an entry without a reason is an error.
func parseAllow(text string, kinds ...string) (map[string]bool, error) {
	allowed := map[string]bool{}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry, reason, _ := strings.Cut(line, "#")
		fields := strings.Fields(entry)
		if len(fields) != 3 || strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("allow list entry %q is not `os package test # reason`", line)
		}
		if slices.Contains(kinds, fields[0]) {
			allowed[fields[1]+" "+fields[2]] = true
		}
	}
	return allowed, nil
}

// allows matches a "package test" key with any amount of the module path cut off.
func allows(allowed map[string]bool, key string) bool {
	for ok := true; ok; _, key, ok = strings.Cut(key, "/") {
		if allowed[key] {
			return true
		}
	}
	return false
}

// gate echoes the test output to log and judges the results.
func gate(events io.Reader, log io.Writer, allowed map[string]bool, parity bool) (string, error) {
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
		// A package without test files "skips" with no test name.
		if done && e.Test != "" {
			results[e.Package+" "+e.Test] = e.Action
		}
	}

	executed := 0
	var skipped, refused, stale []string
	for name, action := range results {
		if action == "skip" {
			skipped = append(skipped, name)
			if !allows(allowed, name) {
				refused = append(refused, name)
			}
			continue
		}
		if allows(allowed, name) {
			stale = append(stale, name)
		}
		if pkg, _, _ := strings.Cut(name, " "); !strings.HasSuffix(pkg, parityPackage) {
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
	slices.Sort(stale)

	summary := fmt.Sprintf("### Tests\n\nexecuted parity cases: %d, skipped tests: %d\n", executed, len(skipped))
	for _, name := range skipped {
		summary += fmt.Sprintf("- skipped: `%s` (allowed: %t)\n", name, allows(allowed, name))
	}
	if parity && executed == 0 {
		return summary, errors.New("internal/parity executed no case")
	}
	if len(refused) > 0 {
		return summary, fmt.Errorf("skipped without an allow list entry: %s", strings.Join(refused, ", "))
	}
	if len(stale) > 0 {
		return summary, fmt.Errorf("allowed to skip here but ran, remove the entry: %s", strings.Join(stale, ", "))
	}
	return summary, nil
}

// share is every of-th name of the output of go test -list, from the part-th on.
func share(list, part string) ([]string, error) {
	var i, of int
	if _, err := fmt.Sscanf(part, "%d/%d", &i, &of); err != nil || i < 1 || i > of {
		return nil, fmt.Errorf("AGHUB_CI_PART=%q is neither `rest` nor like `1/3`", part)
	}
	var names []string
	for _, line := range strings.Fields(list) {
		if strings.HasPrefix(line, "Test") || strings.HasPrefix(line, "Fuzz") || strings.HasPrefix(line, "Example") {
			names = append(names, line)
		}
	}
	// By hash: tests named alike are the slow ones next to each other.
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Compare(crc32.ChecksumIEEE([]byte(a)), crc32.ChecksumIEEE([]byte(b)))
	})
	var out []string
	for n := i - 1; n < len(names); n += of {
		out = append(out, names[n])
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("part %s of %d tests is empty", part, len(names))
	}
	return out, nil
}

// selection is what go test gets for a part: its packages, after a -run.
func selection(part string) ([]string, error) {
	switch part {
	case "":
		return []string{"./..."}, nil
	case "rest":
		out, err := exec.Command("go", "list", "./...").Output()
		if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		return slices.DeleteFunc(strings.Fields(string(out)), func(pkg string) bool { return strings.HasSuffix(pkg, parityPackage) }), nil
	}
	out, err := exec.Command("go", "test", "-list", ".", "."+parityPackage).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("go test -list: %w\n%s", err, out)
	}
	names, err := share(string(out), part)
	if err != nil {
		return nil, err
	}
	return []string{"-run=^(" + strings.Join(names, "|") + ")$", "." + parityPackage}, nil
}

func run() error {
	text, err := os.ReadFile("ci/parity-skips.txt")
	if err != nil {
		return err
	}
	allowed, err := parseAllow(string(text), append(strings.Split(os.Getenv("AGHUB_CI_SKIPS"), ","), runtime.GOOS)...)
	if err != nil {
		return err
	}
	// -count=1: a cached result would not have run against this oracle.
	// Above go test's 10 minute default: parity alone takes over 7 on Windows,
	// where its packages cannot run side by side.
	args := []string{"test", "-count=1", "-timeout=30m", "-json"}
	// Windows: several packages take turns on the one real profile.
	if runtime.GOOS == "windows" && os.Getenv("AGHUB_PARITY_REAL_HOME") == "1" {
		args = append(args, "-p=1")
	}
	part := os.Getenv("AGHUB_CI_PART")
	what, err := selection(part)
	if err != nil {
		return err
	}
	cmd := exec.Command("go", append(append(args, os.Args[1:]...), what...)...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	summary, gateErr := gate(stdout, os.Stdout, allowed, part != "rest")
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
