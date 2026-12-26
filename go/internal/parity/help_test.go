package parity

import (
	"regexp"
	"slices"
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
	// clap names every argument of apply-update there.
	{"--json <RESOURCE|NAME|--outdated|--yes", "|--overwrite-edits|--accept-findings"},
	// The preview's warning is true of this build only with the flag.
	{"this OVERWRITES local edits to them", " if you add --overwrite-edits, and keeps edited skills otherwise"},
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

// The options this build has and the oracle does not (#120), exactly as help
// prints them: one line under -h, a paragraph under --help.
const (
	archiveHelp = "Read the source from a repository ZIP downloaded with a browser instead of fetching it: " +
		"no network at all. <SOURCE> and --ref say what it is recorded as, so a later run updates it"
	networkHelp = "Test the ways to fetch skills (GitHub API, git over https, ZIP and release downloads) " +
		"and show the proxy in use, instead of checking skills. Changes nothing"
	overwriteHelp = "Also replace skills you edited since they were installed. Without it they are kept. " +
		"No copy of your edits is made"
	findingsHelp = "Install content although the check for known warning signs stops it or cannot run. " +
		"That check is no proof of safety either way (see `audit`)"
	pluginArchiveHelp = "Read the repository ZIP downloaded with a browser instead of fetching it; needs no git"
)

// What an update or install may replace or bring in.
const (
	overwriteShort = "      --overwrite-edits  " + overwriteHelp + "\n"
	acceptShort    = "      --accept-findings  " + findingsHelp + "\n"
	overwriteLong  = "      --overwrite-edits\n          " + overwriteHelp + "\n\n"
	acceptLong     = "      --accept-findings\n          " + findingsHelp + "\n\n"
)

var addedShort = map[string][]string{
	"add":                  {acceptShort},
	"apply-update":         {overwriteShort, acceptShort},
	"source accept-rename": {overwriteShort, acceptShort},

	"source sync": {"      --archive <ZIP>    " + archiveHelp + "\n", overwriteShort, acceptShort},
	"doctor":      {"      --network         " + networkHelp + "\n"},

	"plugin marketplace add":    {"      --archive <ZIP>      " + pluginArchiveHelp + "\n"},
	"plugin marketplace update": {"      --archive <ZIP>  " + pluginArchiveHelp + "\n"},
}

var addedLong = map[string][]string{
	"add":                  {acceptLong},
	"apply-update":         {overwriteLong, acceptLong},
	"source accept-rename": {overwriteLong, acceptLong},

	"source sync": {"      --archive <ZIP>\n          " + archiveHelp + "\n\n", overwriteLong, acceptLong},
	"doctor":      {"      --network\n          " + networkHelp + "\n\n"},

	"plugin marketplace add":    {"      --archive <ZIP>\n          " + pluginArchiveHelp + "\n\n"},
	"plugin marketplace update": {"      --archive <ZIP>\n          " + pluginArchiveHelp + "\n\n"},
}

// added is what this build's answer to a help request holds beyond the oracle's.
func added(args []string) []string {
	path := strings.Join(args, " ")
	short := strings.HasSuffix(path, " -h")
	path = strings.TrimPrefix(strings.TrimSuffix(strings.TrimSuffix(path, " -h"), " --help"), "help ")
	path = strings.Replace(path, "source install", "source sync", 1)
	if strings.HasPrefix(path, "plugin marketplace add ") {
		path = "plugin marketplace add"
	}
	if strings.HasPrefix(path, "add skills --command ") {
		path = "add"
	}
	texts := addedLong
	if short {
		texts = addedShort
	}
	return texts[path]
}

// The long names of the two flags move the option columns of some commands.
func helpCase(args []string) parityCase {
	c := parityCase{args: args, added: added(args)}
	c.widened = slices.Contains(c.added, acceptShort)
	return c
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
			t.Run(strings.Join(args, " "), func(t *testing.T) { check(t, helpCase(args)) })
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
		t.Run(args, func(t *testing.T) { check(t, helpCase(line(args))) })
	}
}
