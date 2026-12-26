package updater

import (
	"io"

	"golang.org/x/crypto/blake2b"
)

// Verify is what Install does before it trusts a download, for ci/release/check:
// file is signed by the key publicKey belongs to, as version.
func Verify(publicKey, encoded, version string, file io.Reader) error {
	sig, err := parseSignature(encoded)
	if err != nil {
		return err
	}
	digest, _ := blake2b.New512(nil) // fails for a bad key only
	if _, err := io.Copy(digest, file); err != nil {
		return err
	}
	return sig.verify(publicKey, digest.Sum(nil), version)
}
