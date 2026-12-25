// Command paritygate runs `go test -json ./...` from the module root and fails
// when the tests fail, when internal/parity executed no case, when any test of
// any package skipped that ci/parity-skips.txt does not allow on this OS, or
// when the file allows one here that ran: a merge can bring a stale entry back.
//
//	-shard 2/3 -out f.json   one machine's share of the suite, and what ran
//	-run regexp              only the parity tests matching (a scenario)
//	-merge dir -envs a,b     prove the shards of each environment ran everything once
//
// AGHUB_CI_SKIPS names a second kind of environment (windows-nosymlink) whose
// entries of the list apply too.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const parityPackage = "/internal/parity"

type event struct{ Action, Package, Test, Output string }

// parseAllow reads "os package TestName # reason" lines and returns the
// "package TestName" entries of the given environments; an entry without a
// reason is an error.
func parseAllow(text string, environments ...string) (map[string]bool, error) {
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
		if slices.Contains(environments, fields[0]) {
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

// collect echoes the test output to log and adds to results what each test
// ("package TestName") and each package ("package") did.
func collect(events io.Reader, log io.Writer, results map[string]string) error {
	dec := json.NewDecoder(events)
	for {
		var e event
		if err := dec.Decode(&e); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("reading go test -json: %w", err)
		}
		io.WriteString(log, e.Output)
		if e.Action != "pass" && e.Action != "fail" && e.Action != "skip" {
			continue
		}
		if e.Test != "" {
			results[e.Package+" "+e.Test] = e.Action
		} else if e.Package != "" {
			results[e.Package] = e.Action
		}
	}
}

// leaves are the tests without subtests: a parent is not a case of its own.
func leaves(results map[string]string) []string {
	parents := map[string]bool{}
	for name := range results {
		for i := range name {
			if name[i] == '/' && strings.Contains(name[:i], " ") {
				parents[name[:i]] = true
			}
		}
	}
	var out []string
	for name := range results {
		if strings.Contains(name, " ") && !parents[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func isParity(name string) bool {
	pkg, _, _ := strings.Cut(name, " ")
	return strings.HasSuffix(pkg, parityPackage)
}

// judge counts the parity cases that ran and refuses skips off the list.
// needParity is false for a shard that holds no parity test.
func judge(results map[string]string, allowed map[string]bool, needParity bool) (string, error) {
	executed := 0
	var skipped, refused, stale []string
	for name, action := range results {
		// A package without test files "skips" with no test name.
		if !strings.Contains(name, " ") {
			continue
		}
		if action == "skip" {
			skipped = append(skipped, name)
			if !allows(allowed, name) {
				refused = append(refused, name)
			}
		} else if allows(allowed, name) {
			stale = append(stale, name)
		}
	}
	for _, name := range leaves(results) {
		if results[name] != "skip" && isParity(name) {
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
	if executed == 0 && needParity {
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

// weights are rough seconds on a Windows runner, to even out the shards; only
// the balance depends on them.
var weights = map[string]int{
	"TestWriteScenarios": 170, "TestPlugins": 140, "TestSourceSyncBrokenState": 105, "TestUpdateOnline": 100,
	"TestSourceSync": 80, "TestSkillWritesLockHeld": 60, "TestSkillRemovals": 60, "TestPluginWrites": 55,
	"TestSkillCases": 50, "TestResources": 45, "TestCases": 45, "TestUpdateTransport": 40, "TestInference": 35,
	"TestSkillMoves": 35, "TestSkillWrites": 30, "TestInferenceLooseColumns": 30, "TestHelp": 25, "TestRepair": 25,
	"TestRepairLockHeld": 20, "TestUpdateOffline": 20, "TestUpdateHealBusyLock": 20, "TestWriteLockBusy": 20,
	"TestPluginUsageErrors": 15, "TestInferenceLocked": 15, "TestWindowsNames": 15, "TestInferenceDelete": 10,
	"TestInferenceUsageErrors": 10,
	"internal/skill":           210, "internal/git": 155, "internal/testhome": 45, "internal/skill/lock": 30,
	"internal/cli": 15, "internal/skills": 12, "internal/inference": 12, "internal/update": 12,
}

func weight(unit string) int {
	if _, short, ok := strings.Cut(unit, "/go/"); ok {
		unit = short
	}
	if w := weights[unit]; w > 0 {
		return w
	}
	return 8
}

// split deals the units to n shards, heaviest first, each to the lightest one.
// Every machine computes the same answer from the same list.
func split(units []string, n int) [][]string {
	units = slices.Clone(units)
	slices.SortFunc(units, func(a, b string) int { return cmp.Or(weight(b)-weight(a), strings.Compare(a, b)) })
	shards, load := make([][]string, n), make([]int, n)
	for _, unit := range units {
		light := slices.Index(load, slices.Min(load))
		shards[light] = append(shards[light], unit)
		load[light] += weight(unit)
	}
	return shards
}

// record is what one shard ran.
type record struct {
	Env, Shard string
	Index, Of  int
	// Every parity test and every other package of the module, whoever runs it.
	Tests, Packages []string
	Results         map[string]string
}

func goLines(args ...string) ([]string, error) {
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return strings.Fields(string(out)), nil
}

// goTest adds one `go test -json` run to results.
func goTest(results map[string]string, args ...string) error {
	// -count=1: a cached result would not have run against this oracle.
	// Above go test's 10 minute default: parity alone takes over 7 on Windows.
	cmd := exec.Command("go", append([]string{"test", "-count=1", "-timeout=25m", "-json"}, args...)...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	decodeErr := collect(stdout, os.Stdout, results)
	io.Copy(os.Stdout, stdout) // drain, so Wait cannot block after a decode error
	if err := cmd.Wait(); err != nil {
		return errors.Join(fmt.Errorf("go test: %w", err), decodeErr)
	}
	return decodeErr
}

func summarize(text string) error {
	fmt.Println(text)
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text + "\n")
	return errors.Join(err, f.Close())
}

func run(shard, only, out string) error {
	text, err := os.ReadFile("ci/parity-skips.txt")
	if err != nil {
		return err
	}
	environments := []string{runtime.GOOS}
	if more := os.Getenv("AGHUB_CI_SKIPS"); more != "" {
		environments = append(environments, strings.Split(more, ",")...)
	}
	allowed, err := parseAllow(string(text), environments...)
	if err != nil {
		return err
	}
	results := map[string]string{}
	var testErr error
	var rec record
	needParity := true
	// Windows: several packages take turns on the one real profile.
	var serial []string
	if runtime.GOOS == "windows" && os.Getenv("AGHUB_PARITY_REAL_HOME") == "1" {
		serial = []string{"-p=1"}
	}
	switch {
	case shard != "":
		if _, err := fmt.Sscanf(shard, "%d/%d", &rec.Index, &rec.Of); err != nil || rec.Index < 1 || rec.Index > rec.Of {
			return fmt.Errorf("-shard %q is not i/n", shard)
		}
		tests, err := goLines("test", "-list", "^Test", "./internal/parity")
		if err != nil {
			return err
		}
		// The list ends with "ok <package> <time>".
		rec.Tests = slices.DeleteFunc(tests, func(s string) bool { return !strings.HasPrefix(s, "Test") })
		all, err := goLines("list", "./...")
		if err != nil {
			return err
		}
		rec.Packages = slices.DeleteFunc(all, func(s string) bool { return strings.HasSuffix(s, parityPackage) })
		var mine, packages []string
		for _, unit := range split(append(slices.Clone(rec.Tests), rec.Packages...), rec.Of)[rec.Index-1] {
			if strings.HasPrefix(unit, "Test") {
				mine = append(mine, unit)
			} else {
				packages = append(packages, unit)
			}
		}
		slices.Sort(mine)
		slices.Sort(packages)
		fmt.Printf("shard %s: parity tests %v\npackages %v\n", shard, mine, packages)
		needParity = len(mine) > 0
		if needParity {
			testErr = goTest(results, "-run=^("+strings.Join(mine, "|")+")$", "./internal/parity")
		}
		if len(packages) > 0 {
			testErr = errors.Join(testErr, goTest(results, append(slices.Clone(serial), packages...)...))
		}
	case only != "":
		testErr = goTest(results, "-run="+only, "./internal/parity")
	default:
		testErr = goTest(results, append(serial, "./...")...)
	}

	summary, gateErr := judge(results, allowed, needParity)
	title := strings.TrimSpace(os.Getenv("AGHUB_CI_ENV") + " " + shard)
	if title != "" {
		summary = "## " + title + "\n\n" + summary
	}
	if err := summarize(summary); err != nil {
		return err
	}
	if out != "" {
		rec.Env, rec.Shard, rec.Results = os.Getenv("AGHUB_CI_ENV"), shard, results
		data, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			return err
		}
	}
	return errors.Join(testErr, gateErr)
}

// merge proves, per environment, that the shards together ran every parity test
// and every package exactly once, and that the environments ran the same cases.
func merge(records []record, envs []string) (string, error) {
	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	table := "| environment | shards | parity cases run | skipped | failed | packages |\n|---|---|---|---|---|---|\n"
	var first []string
	var firstEnv string
	for _, env := range envs {
		var shards []record
		for _, r := range records {
			if r.Env == env {
				shards = append(shards, r)
			}
		}
		if len(shards) == 0 {
			fail("%s: no shard reported", env)
			continue
		}
		indexes := map[int]bool{}
		ran := map[string]int{} // unit or case -> shards that have it
		results := map[string]string{}
		for _, r := range shards {
			indexes[r.Index] = true
			if r.Of != len(shards) || !slices.Equal(r.Tests, shards[0].Tests) || !slices.Equal(r.Packages, shards[0].Packages) {
				fail("%s: shard %s does not describe the same %d-shard run as the others", env, r.Shard, len(shards))
			}
			for name, action := range r.Results {
				if isParity(name) && !strings.Contains(name, " ") {
					continue // every shard runs a part of this package
				}
				ran[name]++
				results[name] = action
			}
		}
		for i := range len(shards) {
			if !indexes[i+1] {
				fail("%s: shard %d is missing", env, i+1)
			}
		}
		for name, times := range ran {
			if times > 1 {
				fail("%s: %s ran in %d shards", env, name, times)
			}
		}
		for _, test := range shards[0].Tests {
			found := false
			for name := range ran {
				if isParity(name) && strings.HasSuffix(name, " "+test) {
					found = true
					break
				}
			}
			if !found {
				fail("%s: parity test %s ran in no shard", env, test)
			}
		}
		for _, pkg := range shards[0].Packages {
			if ran[pkg] == 0 {
				fail("%s: package %s ran in no shard", env, pkg)
			}
		}
		var cases []string
		executed, skipped, failed := 0, 0, 0
		for _, name := range leaves(results) {
			if results[name] == "fail" {
				failed++
			}
			if !isParity(name) {
				continue
			}
			cases = append(cases, name)
			if results[name] == "skip" {
				skipped++
			} else {
				executed++
			}
		}
		if first == nil {
			first, firstEnv = cases, env
		} else if !slices.Equal(first, cases) {
			missing := func(a, b []string) []string {
				return slices.DeleteFunc(slices.Clone(a), func(s string) bool { _, ok := slices.BinarySearch(b, s); return ok })
			}
			fail("%s and %s differ in cases: only in the first %v, only in the second %v", firstEnv, env, missing(first, cases), missing(cases, first))
		}
		table += fmt.Sprintf("| %s | %d | %d | %d | %d | %d |\n", env, len(shards), executed, skipped, failed, len(shards[0].Packages))
	}
	summary := "### Shards\n\n" + table
	if len(problems) > 0 {
		slices.Sort(problems)
		return summary, errors.New(strings.Join(problems, "\n"))
	}
	return summary + "\nEvery parity test and package ran in exactly one shard of each environment, and all environments ran the same parity cases.\n", nil
}

func runMerge(dir, envs string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	var records []record
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var r record
		if err := json.Unmarshal(data, &r); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		records = append(records, r)
	}
	summary, mergeErr := merge(records, strings.Split(envs, ","))
	return errors.Join(summarize(summary), mergeErr)
}

func main() {
	shard := flag.String("shard", "", "run share i of n, as i/n")
	only := flag.String("run", "", "run only the parity tests matching")
	out := flag.String("out", "", "write what ran to this file")
	dir := flag.String("merge", "", "check the shard files in this directory")
	envs := flag.String("envs", "", "with -merge: the environments that must have reported")
	flag.Parse()
	var err error
	if *dir != "" {
		err = runMerge(*dir, *envs)
	} else {
		err = run(*shard, *only, *out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "paritygate:", err)
		os.Exit(1)
	}
}
