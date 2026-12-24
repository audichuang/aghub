package skill

import (
	"errors"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

// Frontmatter is the raw frontmatter map of a SKILL.md, for callers that must
// keep keys Skill does not model. Only string keys are kept.
type Frontmatter struct {
	Keys   []string // in document order
	Values map[string]*serdeyaml.Node
}

// String returns the value of key if YAML types it as a string (serde_yaml's
// rules, not go-yaml's: "yes" and dates are strings).
func (f *Frontmatter) String(key string) (string, bool) {
	return text(f.Values[key])
}

// text is a string node's value, whatever its custom tag.
func text(n *serdeyaml.Node) (string, bool) {
	if n == nil || n.Kind != serdeyaml.Scalar || n.Tag != serdeyaml.Str {
		return "", false
	}
	return n.Value, true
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
	root, err := serdeyaml.Parse(parts[1])
	if err != nil {
		return nil, "", errors.New("Invalid YAML in frontmatter: " + err.Error())
	}
	if root == nil || root.Kind != serdeyaml.Mapping {
		return nil, "", errNotAMapping
	}
	f := &Frontmatter{Values: map[string]*serdeyaml.Node{}}
	for i := 0; i < len(root.Content); i += 2 {
		if key, ok := text(root.Content[i]); ok {
			f.Keys = append(f.Keys, key)
			f.Values[key] = root.Content[i+1]
		}
	}
	return f, strings.TrimSpace(parts[2]), nil
}

// versionString is how a `version` is shown: a string as is, a number as
// Rust's f64 Display, anything else re-serialized as YAML.
func versionString(n *serdeyaml.Node) string {
	if s, ok := text(n); ok {
		return s
	}
	if n.Kind != serdeyaml.Scalar || n.Tag != serdeyaml.Int && n.Tag != serdeyaml.Float {
		s, _ := serdeyaml.Marshal(n) // "" for what serde_yaml cannot write
		return strings.TrimSpace(s)
	}
	switch n.Value {
	case ".nan":
		return "NaN"
	case ".inf", "-.inf":
		return strings.Replace(n.Value, ".", "", 1)
	}
	f, _ := strconv.ParseFloat(n.Value, 64)
	return strconv.FormatFloat(f, 'f', -1, 64)
}
