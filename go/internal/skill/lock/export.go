package lock

import "github.com/audichuang/aghub/go/internal/settings"

// Canonicalize is std::fs::canonicalize, with each name as the volume stores it.
func Canonicalize(path string) (string, error) { return canonicalize(path) }

// ParseJSON reads data with serde_json's acceptance rules: objects come back as
// *Object, numbers as json.Number.
func ParseJSON(data []byte) (any, error) {
	v, err := parseJSON(data)
	if err != nil {
		// The warning for a corrupt file quotes serde_json's words.
		if syntax := settings.SyntaxError(data); syntax != nil {
			err = syntax
		}
	}
	return v, err
}
