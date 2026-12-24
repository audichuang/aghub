//go:build testhooks

package update

import (
	"fmt"
	"os"
)

// The Rust debug build serves every fetch from AGHUB_TEST_SOURCE_FETCH_ROOT;
// building with -tags testhooks lets crates/cli/tests/cli_tests.rs drive this
// build the same way. Releases are built without the tag.

func fixtureRoot() string { return os.Getenv("AGHUB_TEST_SOURCE_FETCH_ROOT") }

// fixtureLog counts the requests the hook serves, one line each.
func fixtureLog(kind string) {
	log := os.Getenv("AGHUB_TEST_SOURCE_FETCH_LOG")
	if log == "" {
		return
	}
	if f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666); err == nil {
		fmt.Fprintln(f, kind)
		f.Close()
	}
}
