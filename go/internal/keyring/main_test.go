package keyring

import (
	"os"
	"testing"

	"github.com/audichuang/aghub/go/internal/testhome"
)

// No redirect: the macOS keychain is found through HOME.
func TestMain(m *testing.M) {
	check := testhome.Guard()
	os.Exit(check(m.Run()))
}
