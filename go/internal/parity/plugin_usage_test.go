package parity

import (
	"strings"
	"testing"
)

// The plugin commands' usage errors, stderr included.
func TestPluginUsageErrors(t *testing.T) {
	cases := [][]string{
		{"plugin", "install", "a@b", "--scope", ""},
		{"plugin", "validate", ""},
		{"plugin", "validate", "", "--json"},
		{"plugin", "validate", "", "--bogus"},
	}
	for _, args := range strings.Split(`plugin --json
plugin marketplace -v
plugin -g
plugin --
plugin --json --
plugin --bogus
plugin --json --bogus
plugin --availabl list
--bogus plugin list
--project-root nope plugin list
--versio plugin list
--help=1 plugin
--json=1 plugin list
-g --json=1 plugin enable -a
plugin list --projec
plugin list --bogus
plugin list --json --bogus
plugin list --bogus -h
plugin list -gx
plugin list -g=1
plugin list extra
plugin list --available --available
plugin list --available=true
plugin list --available --json=1
plugin list --json --help=1
plugin list -a
plugin list -a -g
plugin list --agent=x --agent=y
plugin -- list
plugin -- instal
plugin install
plugin install --scope local
plugin install --json
plugin install a b
plugin install a@b --bogus
plugin install a@b -x
plugin install --scop x
plugin install a@b --scope bad
plugin install a@b --scope glob
plugin install a@b --scope
plugin install a@b --scope --json
plugin install a@b --scope bad --bogus
plugin install a@b --scope local --scope bad
plugin install a@b --scope local --json=1
plugin prune --dryrun
plugin prune --scope local --dry-run=1
plugin uninstall --sparse
plugin uninstall --prune --keep-data=1
plugin uninstall a@b --prune=1
plugin validate
plugin marketplace add
plugin marketplace add x --sparse
plugin marketplace add --sparse a b
plugin marketplace add x --sparse a --json=1
plugin marketplace update a b
plugin marketplace update a --bogus
plugin marketplace update a --json=1
plugin bogus
plugin lis
plugin instal
plugin e
plugin marketplace lst
help plugin --json
help plugin list --json
plugin help bogus
help help plugin
plugin help help x
-a x plugin bogus
-a claude -a x plugin --sparse
-ga claude plugin list
-vga cursor plugin list
plugin -va claude list
plugin list -vaclaude
-a --version plugin list
-a a -a b --version plugin
-a= plugin list
plugin list -a=
plugin list -va=
plugin list -a==
plugin list -a=,
plugin list -a=claude
plugin list -a= -h
-a a -a b plugin
-a a -a b plugin --
-a a -a b plugin -h
-a a -a b plugin --help
-a a -a b plugin list
-a a -a b plugin list -h
-a a -a b plugin list --help
-a a -a b plugin --json
-a a -a b plugin help
-a a -a b plugin help list
-a a -a b plugin help help
-a a -a b help plugin list
-a a -a b plugin install
plugin -a a -a b marketplace
plugin -a a -a b marketplace list -h
plugin -a a -a b help marketplace add
plugin marketplace -a a -a b add --help
-a a -g -a b plugin list -h
-a a -a b plugin -a a -a b list
-g get -h plugin`, "\n") {
		cases = append(cases, line(args))
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			base := tempBase(t)
			one := func(name, bin string) result {
				s := newSandbox(t, base, name)
				installFakeClaude(s, nil)
				r := s.exec(bin, args...)
				s.wipe()
				// clap names the binary after the file it runs as.
				r.stderr = strings.ReplaceAll(s.printed(r.stderr), "aghub-cli.exe", "aghub-cli")
				return r
			}
			want, got := one("o", oracleBin), one("g", goBin)
			// --archive is this build's own: in the help and in clap's usage line.
			got.stdout = strings.Replace(got.stdout, addedLong["plugin marketplace add"][0], "", 1)
			got.stderr = strings.Replace(got.stderr, "|--archive <ZIP>", "", 1)
			if got != want {
				t.Errorf("%q: exit %d, oracle %d\n--- oracle stderr\n%s--- go stderr\n%s--- stdout\n%q %q",
					args, got.code, want.code, want.stderr, got.stderr, want.stdout, got.stdout)
			}
		})
	}
}
