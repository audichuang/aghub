package parity

import (
	"strings"
	"testing"
)

// TestUpdateUsageErrors: clap's wording for `check` and `source`. The bare
// --write-result differs on purpose (#116).
func TestUpdateUsageErrors(t *testing.T) {
	cases := [][]string{
		{"check", ""}, {"check", "skills", "--write-result", ""}, {"source", "diff", "", "--bogus"},
	}
	for _, args := range strings.Split(`check
check mcps
checks
cheks skills
sources list
check skil
check SKILLS
check -- mcps
check skills extra
check skills --online=true
check skills --online=false
check skills --json --json
check skills --ref x
check skills --check-remot
check skills --check-remote --online
check skills --write-result -x.json
check skills --write-result a b
check skills --write-result=a --write-result=b
check skills --write-result=a --write-reslt
check --write-result skills
check --write-result= --online
source
source --json
source -a list
source instal
source sinc
source bogus
source help bogus
source -- list
source list x
source list --jso
source diff
source diff a b
source diff o/r --ref
source diff o/r --ref -x --json
source diff o/r --ref a --git-ref b
source diff o/r --git-re x
source diff --online
source diff --online --bogus
source diff --online=1
source diff o/r --online=1
source diff o/r --online --json=1
source sync
source sync --universal
source sync o/r --skill
source sync o/r --universal --yes=1
source install --bogus
source accept-rename
source accept-rename a
source accept-rename a b c
-a x -a y check skills
-g -a source
-a check`, "\n") {
		cases = append(cases, line(args))
	}
	for _, args := range cases {
		c := parityCase{args: args}
		// clap names every argument here, this build's own too.
		if strings.HasSuffix(strings.Join(args, " "), "--universal --yes=1") {
			c.addedErr = "|--archive <ZIP>|--overwrite-edits|--accept-findings"
		}
		t.Run(strings.Join(args, " "), func(t *testing.T) { check(t, c) })
	}
}
