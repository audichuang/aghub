package parity

import (
	"errors"
	"io"
	"os"
	"runtime"

	"github.com/audichuang/aghub/go/internal/cli"
	"github.com/audichuang/aghub/go/internal/inference"
)

// The Go side of a parity run must never reach a real keyring by accident: it
// gets the file named by $AGHUB_TEST_CREDENTIAL_FILE, else a store that fails.
// The native one is used only on CI's throwaway runners, and on Linux when the
// case points the bus somewhere that has no keyring ($AGHUB_TEST_NO_KEYRING).
func init() {
	if os.Getenv(asCLI) == "" {
		return
	}
	cli.InferenceCredentials = func(warn io.Writer, verbose bool) inference.CredentialStore {
		if path := os.Getenv("AGHUB_TEST_CREDENTIAL_FILE"); path != "" {
			return inference.FileCredentials{Path: path}
		}
		noBus := runtime.GOOS == "linux" && os.Getenv("AGHUB_TEST_NO_KEYRING") == "1"
		if noBus || os.Getenv("AGHUB_TEST_NATIVE_KEYRING") == "1" && os.Getenv("CI") != "" {
			return &inference.NativeCredentials{Warn: warn, Verbose: verbose}
		}
		return refusedKeyring{}
	}
}

type refusedKeyring struct{}

var errRefused = errors.New("test: refusing to reach the OS keyring")

func (refusedKeyring) APIKey(string) (string, bool, error) { return "", false, errRefused }
func (refusedKeyring) SetAPIKey(string, string) error      { return errRefused }
func (refusedKeyring) DeleteAPIKey(string) error           { return errRefused }
