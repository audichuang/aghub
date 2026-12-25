//go:build windows && winfail

package winfail

import (
	"regexp"
	"strings"

	"github.com/audichuang/aghub/go/internal/atomicfile"
)

// deliberate names why this build may differ from Rust under a fault, "" when
// it may not. The rules of every write have already been checked for it.
func deliberate(where string, ref reference, ours, rust outcome, rustBroken []string) string {
	unchanged := diff(ours.before, ours.after) == ""
	switch {
	// Rust's rename gives up where this one waits, or renames over a sharer.
	case strings.Contains(where, "held") && ours.res.code == 0 && rust.res.code != 0 &&
		sharing.MatchString(rust.res.stdout+rust.res.stderr):
		return "Go's rename replaces a file others have open and waits a short hold out, where Rust's write fails"
	case ours.res.code != 0 && ours.res == rust.res && unchanged && len(rustBroken) > 0:
		return "both refuse; Rust leaves debris behind and this build does not"
	// The driver, not this code, picks the SQLite result code.
	case ours.res.code == rust.res.code && unchanged && strings.Contains(ours.res.stderr, "disk I/O error") &&
		sqliteCode.ReplaceAllString(ours.res.stderr, "") == sqliteCode.ReplaceAllString(rust.res.stderr, ""):
		return "the SQLite drivers report different extended result codes for the same I/O error (Rust's 266, Go's 10)"
	}
	if unchanged && refusedHeld(where, ours, rust) {
		return heldReason
	}
	// Rust rewrites a file in place, into the room it already has.
	if ours.res.code != 0 && rust.res.code == 0 && strings.Contains(ours.res.stderr, "(os error 112)") &&
		diff(ours.before, ours.after) == "" {
		return "the new file is written beside the old one, so a full disk refuses it and keeps the old one"
	}
	return ""
}

// refusedHeld is a permanent hold this build gives up on where Rust writes the
// held file in place. A hold that ends is not covered: it must succeed.
func refusedHeld(where string, ours, rust outcome) bool {
	return strings.Contains(where, "held") && !strings.Contains(where, " for 1s") &&
		ours.res.code != 0 && rust.res.code == 0 && strings.Contains(ours.res.stderr, atomicfile.ErrHeld.Error())
}

const heldReason = "a config held without delete sharing is not overwritten in place as Rust does: exit 1, that file stays old, a retry completes"

var sharing = regexp.MustCompile(`\(os error (5|32)\)`)

var sqliteCode = regexp.MustCompile(`\(code: \d+\)`)

var shared = []struct {
	match  *regexp.Regexp
	reason string
}{
	{regexp.MustCompile(`^skill add( from| project)? \| (TerminateProcess|Ctrl\+C|Ctrl\+Break|console closed): (torn: \S*\.aghub/pk|the next run does not work)`),
		"skill add copies straight into the Master: a kill leaves part of it, and later adds refuse it"},
	{regexp.MustCompile(`^skill add( from| project)? \| disk full[^|]*\| \$D: broken in both builds: (\S*\.aghub/|the next run does not work)`),
		"skill add copies straight into the Master: a full disk leaves part of it, and later adds refuse it"},
	// Rows of the old database, not a corrupt one.
	{regexp.MustCompile(`(?s)^inference delete \| (TerminateProcess|Ctrl\+C|Ctrl\+Break|console closed): torn: \$D/inference_providers\.db is neither version\n.*is:  file (agent_provider_bindings|inference_models) `),
		"inference delete detaches one agent after another: a kill in between leaves the earlier ones detached, and a retry finishes"},
	// Only config.toml left behind: the retry finds no binding to remove.
	{regexp.MustCompile(`(?s)^inference delete \| (TerminateProcess|Ctrl\+C|Ctrl\+Break|console closed): the next run does not work: exit 0\n.*\nnot new: ~/\.codex/config\.toml$`),
		"inference delete unbinds Codex before config.toml is written: after a kill in between, the retry succeeds and config.toml still names the deleted provider (both builds, by their code)"},
	{regexp.MustCompile(`^inference update \| (TerminateProcess|Ctrl\+C|Ctrl\+Break|console closed): torn: \$D/inference_providers\.db`),
		"inference update writes the provider row and its models separately"},
	{regexp.MustCompile(`^inference add \| (TerminateProcess|Ctrl\+C|Ctrl\+Break|console closed): (torn: \$D/inference_providers\.db|the next run does not work)`),
		"inference add writes the provider row and its models separately, so a kill between them leaves half a provider under the name"},
	// The targets are agent configs only: a torn database from anything else
	// is still a failure.
	{regexp.MustCompile(`^inference delete \| [^|]*\| ~/\.(codex|claude|config)[^:]*: broken in both builds: \$D/inference_providers\.db is neither version`),
		"inference delete detaches one agent after another and undoes nothing when a later one fails; a retry continues"},
	{regexp.MustCompile(`^inference delete \| [^|]*\| ~/\.codex[^:]*: broken in both builds: the next run does not work`),
		"inference delete drops the Codex binding before config.toml is written, so a retry leaves config.toml naming the deleted provider (fixed in Go only)"},
	{regexp.MustCompile(`(?s)^sub-agent delete \| (TerminateProcess|Ctrl\+C|Ctrl\+Break|console closed): a later .*recovery tombstone already exists`),
		"a delete killed after parking the file leaves <name>.md.aghub-tomb, and every later delete refuses"},
}

// knownShared names a defect this build has because Rust has it, "" for a new
// one. Each entry is reported with a reproduction, not fixed here.
func knownShared(failure string) string {
	for _, s := range shared {
		if s.match.MatchString(failure) {
			return s.reason
		}
	}
	return ""
}
