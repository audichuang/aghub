package lock

import "testing"

// Messages as the Rust build words them, without the value.
func TestDecodeFailureIsWordedAsSerde(t *testing.T) {
	for content, want := range map[string]string{
		`{}`:                              "missing field `version` at line 1 column 2",
		`[]`:                              "invalid type: sequence, expected struct SkillLockFile at line 1 column 0",
		`{"version":"3","skills":{}}`:     `invalid type: string, expected u32 at line 1 column 14`,
		`{"version":3,"skills":{"a":{}}}`: "missing field `source` at line 1 column 29",
	} {
		if _, err := decodeGlobal([]byte(content)); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", content, err, want)
		}
	}
}
