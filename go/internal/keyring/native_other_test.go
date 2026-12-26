//go:build !windows && !darwin

package keyring_test

import "testing"

func disallowPrompts(*testing.T) {}

// The oracle finding Go's item (and the reverse) already proves the attributes.
func sameLayout(*testing.T, string, string) {}
