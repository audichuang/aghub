//go:build !testhooks

package update

// fixtureRoot is the fetch hook of the testhooks build; see testhook_on.go.
func fixtureRoot() string { return "" }

func fixtureLog(string) {}
