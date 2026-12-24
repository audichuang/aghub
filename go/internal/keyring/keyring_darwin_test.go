package keyring

import (
	"errors"
	"testing"
)

// Binds every framework symbol and reads an error text; no keychain is touched.
func TestFrameworkBindings(t *testing.T) {
	if err := load(); err != nil {
		t.Fatal(err)
	}
	if err := statusError(errSecItemNotFound); !errors.Is(err, ErrNotFound) {
		t.Errorf("not found = %v", err)
	}
	if got := statusError(-25308).Error(); got != "Platform failure: User interaction is not allowed." {
		t.Errorf("message = %q", got)
	}
}
