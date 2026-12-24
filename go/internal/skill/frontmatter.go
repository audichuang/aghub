package skill

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// Frontmatter is the raw frontmatter map of a SKILL.md, for callers that must
// keep keys Skill does not model. Only string keys are kept.
type Frontmatter struct {
	Keys   []string // in document order
	Values map[string]any
}

// String returns the value of key if YAML types it as a string (serde_yaml's
// rules, not go-yaml's: "yes" and dates are strings).
func (f *Frontmatter) String(key string) (string, bool) {
	v, ok := untag(f.Values[key]).(string)
	return v, ok
}

func (f *Frontmatter) optional(key string) *string {
	if v, ok := f.String(key); ok {
		return &v
	}
	return nil
}

var (
	errMissingFrontmatter  = errors.New("SKILL.md must start with YAML frontmatter (---)")
	errUnclosedFrontmatter = errors.New("SKILL.md frontmatter not properly closed with ---")
	errNotAMapping         = errors.New("SKILL.md frontmatter must be a YAML mapping")
)

func invalidYAML(message string) error {
	return errors.New("Invalid YAML in frontmatter: " + message)
}

// ParseFrontmatter splits content at its "---" fences and returns the
// frontmatter map and the trimmed body.
func ParseFrontmatter(content string) (*Frontmatter, string, error) {
	if !strings.HasPrefix(content, "---") {
		return nil, "", errMissingFrontmatter
	}
	parts := strings.SplitN(content, "---", 3)
	if len(parts) < 3 {
		return nil, "", errUnclosedFrontmatter
	}
	value, err := decodeYAML(parts[1])
	if err != nil {
		return nil, "", err
	}
	root, ok := untag(value).(*yamlMap)
	if !ok {
		return nil, "", errNotAMapping
	}
	f := &Frontmatter{Values: map[string]any{}}
	for i, key := range root.keys {
		if key, ok := untag(key).(string); ok {
			f.Keys = append(f.Keys, key)
			f.Values[key] = root.values[i]
		}
	}
	return f, strings.TrimSpace(parts[2]), nil
}

// versionString is how a `version` is shown: a string as is, a number as
// Rust's f64 Display, anything else re-serialized as YAML.
func versionString(value any) string {
	var f float64
	switch v := untag(value).(type) {
	case string:
		return v
	case uint64:
		f = float64(v)
	case int64:
		f = float64(v)
	case float64:
		f = v
	default:
		return strings.TrimSpace(encodeYAML(value))
	}
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}
