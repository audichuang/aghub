package updater

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
)

// The signatures are minisign's, as Tauri's bundler makes them: the feed and the
// Tauri configuration hold the text of a .sig and of a .pub file, in base64.

var errSignature = errors.New("the signature of the update does not match")

type signature struct {
	keyID   []byte
	sig     []byte
	comment string // the trusted one, signed by global
	global  []byte
}

// decodeLines is the lines of a base64 encoded minisign file.
func decodeLines(encoded string) ([]string, error) {
	text, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines, nil
}

// decodeKey splits a minisign line into its algorithm, key id and the rest,
// which is size bytes long.
func decodeKey(line string, size int) (algorithm string, id, rest []byte, err error) {
	raw, err := base64.StdEncoding.DecodeString(line)
	if err != nil {
		return "", nil, nil, err
	}
	if len(raw) != 10+size {
		return "", nil, nil, errors.New("not a minisign file")
	}
	return string(raw[:2]), raw[2:10], raw[10:], nil
}

func parseSignature(encoded string) (signature, error) {
	lines, err := decodeLines(encoded)
	if err != nil || len(lines) != 4 {
		return signature{}, errSignature
	}
	algorithm, id, sig, err := decodeKey(lines[1], ed25519.SignatureSize)
	comment, ok := strings.CutPrefix(lines[2], "trusted comment: ")
	// "Ed" signs the file itself, which would have to be in memory at once.
	if err != nil || !ok || algorithm != "ED" {
		return signature{}, errSignature
	}
	global, err := base64.StdEncoding.DecodeString(lines[3])
	if err != nil {
		return signature{}, errSignature
	}
	return signature{id, sig, comment, global}, nil
}

// verify checks the BLAKE2b-512 digest of a file, and that the file was signed
// as version: a feed cannot pass an old release off as a new one.
func (s signature) verify(publicKey string, digest []byte, version string) error {
	lines, err := decodeLines(publicKey)
	if err != nil {
		return err
	}
	_, id, key, err := decodeKey(lines[len(lines)-1], ed25519.PublicKeySize)
	if err != nil {
		return err
	}
	if !bytes.Equal(id, s.keyID) ||
		!ed25519.Verify(key, digest, s.sig) ||
		!ed25519.Verify(key, append(bytes.Clone(s.sig), s.comment...), s.global) {
		return errSignature
	}
	for field := range strings.SplitSeq(s.comment, "\t") {
		if signed, ok := strings.CutPrefix(field, "version:"); ok && signed == version {
			return nil
		}
	}
	return errors.New("the update is not signed as version " + version)
}
