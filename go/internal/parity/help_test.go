package parity

import (
	"regexp"
	"strings"
	"testing"
)

// goOnlyText is every piece a Go-only command adds to text the oracle also
// prints: after says which oracle text gets it. Each must be there once,
// exactly as written; anything else still has to match.
var goOnlyText = []struct{ after, added string }{
	// The root help.
	{"\n  skill-usage  ", "  audit         Look for known warning signs in installed skills or a folder (read-only)\n"},
	// "'aghub-cli' requires a subcommand" lists them.
	{"skill-usage, help]", "audit, "},
	// And a typo close to it suggests it.
	{"similar subcommands exist: 'transfer', 'enable', 'agents', ", "'audit', "},
}

// withoutGoOnly takes goOnlyText out of what the Go build printed.
func withoutGoOnly(t *testing.T, want, got string) string {
	t.Helper()
	for _, text := range goOnlyText {
		if !strings.Contains(want, text.after) {
			continue
		}
		if strings.Count(got, text.added) != 1 {
			t.Errorf("the added text %q is not there once", text.added)
		}
		got = strings.Replace(got, text.added, "", 1)
	}
	return got
}

var (
	commandSection = regexp.MustCompile(`(?m)^Commands:\n((?:  .*\n)+)`)
	commandName    = regexp.MustCompile(`(?m)^  (\S+)`)
)

// TestHelp compares the help text of every command, discovered from the
// oracle's own listings.
func TestHelp(t *testing.T) {
	tree := newSandbox(t, tempBase(t), "o")
	seen := 0
	var walk func(path []string)
	walk = func(path []string) {
		seen++
		for _, args := range [][]string{
			append(path[:len(path):len(path)], "-h"),
			append(path[:len(path):len(path)], "--help"),
			append([]string{"help"}, path...),
		} {
			t.Run(strings.Join(args, " "), func(t *testing.T) { check(t, parityCase{args: args}) })
		}
		section := commandSection.FindStringSubmatch(tree.exec(oracleBin, append(path[:len(path):len(path)], "-h")...).stdout)
		if section == nil {
			return
		}
		for _, name := range commandName.FindAllStringSubmatch(section[1], -1) {
			if name[1] != "help" { // "help help" is among the cases below
				walk(append(path[:len(path):len(path)], name[1]))
			}
		}
	}
	walk(nil)
	if seen < 50 {
		t.Errorf("only %d commands found in the oracle's help", seen)
	}

	// Where a help request stands among other arguments, and what wins.
	for _, args := range []string{
		"help", "help --help", "help -h", "help help", "agents help", "agents help list", "agents help help",
		"agents help --help", "help agents help", "help agents list extra", "help coverage -h",
		"help coverage --help", "help --json coverage", "-g help coverage", "coverage -h extra",
		"coverage extra -h", "get bogus -h", "get bogus extra -h", "get -h bogus", "get skills x -h",
		"bogus -h", "agents bogus --help", "--nope -h", "-h --nope", "coverage -h --nope",
		"coverage -g -g -h", "coverage -h -g -g", "-Vh", "-hV", "coverage -gh", "coverage -hg", "-h coverage",
		"--help coverage", "-h coverage --help", "--help=1", "--help=1 coverage", "-h=1", "-h1",
		"coverage -a -h", "coverage -a", "transfer skill --to codex -h", "transfer skill --to -h",
		"transfer skill --from-agent nope -h", "transfer skill --from-agent nope", "source install --help",
		"help source install", "help migrate", "migrate -h", "plugin marketplace add x --sparse a -h",
		"plugin validate -h", "apply-update skills --outdated a b -h",
		// Not "check skills --write-result -h": the bare flag is valid here, so -h shows help (#116).
		"coverage --help -h", "-a bogus coverage -h", "-- -h", "coverage -- -h",
		"add skills --command a --url b -h", "add skills --timeout x -h", "help help help",
		"help help coverage", "help skill-usage x", "help -g", "update skills -h", "update bogus x -h",
		"agents enable a b -h", "agents enable -h a b", "inference add --format zz -h", "get --help=",
		"check skills --write-result= -h", "help -- coverage", "agents --help list", "agents -h list",
		"plugin install --scope bogus -h", "source diff --online -h",
	} {
		t.Run(args, func(t *testing.T) { check(t, parityCase{args: line(args)}) })
	}
}
