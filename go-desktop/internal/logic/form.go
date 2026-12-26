package logic

// lib/form-utils.ts, lib/key-pair-utils.ts and lib/preference-write.ts. The
// validators return translation keys, "" when the value is fine.

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

// KeyPair is one row of the env or header editor.
type KeyPair struct {
	ID    string `json:"id,omitzero"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

var nextPair atomic.Int64

func NewKeyPairID() string { return "keypair-" + strconv.FormatInt(nextPair.Add(1)-1, 10) }

// KeyPairsToMap keeps the last value of a repeated key.
func KeyPairsToMap(pairs []KeyPair) map[string]string {
	out := map[string]string{}
	for _, p := range pairs {
		out[p.Key] = p.Value
	}
	return out
}

// MapToKeyPairs orders the rows by key: a Go map keeps no order.
func MapToKeyPairs(m map[string]string) []KeyPair {
	return mapped(slices.Sorted(maps.Keys(m)), func(k string) KeyPair { return KeyPair{NewKeyPairID(), k, m[k]} })
}

type KeyPairError struct {
	Key   string `json:"key,omitzero"`
	Value string `json:"value,omitzero"`
}

func ValidateKeyPairs(pairs []KeyPair) []KeyPairError {
	errors := make([]KeyPairError, len(pairs))
	seen := map[string][]int{}
	for i, p := range pairs {
		key, value := trim(p.Key), trim(p.Value)
		switch {
		case key == "" && value == "":
		case key == "":
			errors[i].Key = "validationKeyRequired"
		case value == "":
			errors[i].Value = "validationValueRequired"
		default:
			seen[key] = append(seen[key], i)
		}
	}
	for _, rows := range seen {
		if len(rows) > 1 {
			for _, i := range rows {
				errors[i].Key = "validationDuplicateKey"
			}
		}
	}
	return errors
}

func KeyPairErrorMessage(errors []KeyPairError) string {
	for _, e := range errors {
		if e.Key != "" {
			return e.Key
		}
		if e.Value != "" {
			return e.Value
		}
	}
	return ""
}

func ValidateHTTPURL(value string) string {
	if trim(value) == "" {
		return "validationUrlRequired"
	}
	u, ok := parseURL(value)
	switch {
	case !ok:
		return "validationUrlInvalid"
	case u.scheme != "http" && u.scheme != "https":
		return "validationUrlProtocol"
	}
	return ""
}

// ValidatePositiveInteger accepts a blank value.
func ValidatePositiveInteger(value string) string {
	digits := strings.TrimFunc(value, func(r rune) bool { return r >= '0' && r <= '9' }) == ""
	if trim(value) == "" || digits && strings.Trim(value, "0") != "" {
		return ""
	}
	return "validationTimeoutPositiveInteger"
}

// PreferenceNotReadError refuses a write over a value that was never read.
type PreferenceNotReadError struct{ Preference string }

func (e *PreferenceNotReadError) Error() string {
	return fmt.Sprintf(`refusing to write "%s": its stored value was never read, so any write would overwrite it with a fallback`, e.Preference)
}

// PreferenceWriteBasis is what a change is applied to: the value read, the
// fallback when nothing was saved yet. It is false when the read failed, as the
// fallback then on screen would replace what is stored.
func PreferenceWriteBasis[T any](read bool, cached *T, fallback T) (T, bool) {
	if !read || cached == nil {
		return fallback, read
	}
	return *cached, true
}

// WritePreference shows next at once, and puts previous back, on screen and in
// storage, when it cannot be saved.
func WritePreference[T any](previous, next T, show func(T), save func(T) error) error {
	show(next)
	err := save(next)
	if err != nil {
		show(previous)
		_ = save(previous) // the first failure is the one to report
	}
	return err
}
