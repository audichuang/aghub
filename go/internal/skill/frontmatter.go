package skill

import (
	"bytes"
	"errors"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Frontmatter is the raw frontmatter map of a SKILL.md, for callers that must
// keep keys Skill does not model. Only string keys are kept.
type Frontmatter struct {
	Keys   []string // in document order
	Values map[string]*yaml.Node
}

// String returns the value of key if YAML types it as a string (serde_yaml's
// rules, not go-yaml's: "yes" and dates are strings).
func (f *Frontmatter) String(key string) (string, bool) {
	n, ok := f.Values[key]
	if !ok {
		return "", false
	}
	v, ok := scalar(n).(string)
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
	return errors.New("Invalid YAML in frontmatter: " + strings.TrimPrefix(message, "yaml: "))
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
	root, err := decodeYAML(parts[1])
	if err != nil {
		return nil, "", err
	}
	if root == nil || resolve(root).Kind != yaml.MappingNode {
		return nil, "", errNotAMapping
	}
	root = resolve(root)
	f := &Frontmatter{Values: map[string]*yaml.Node{}}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if key, ok := scalar(root.Content[i]).(string); ok {
			f.Keys = append(f.Keys, key)
			f.Values[key] = root.Content[i+1]
		}
	}
	return f, strings.TrimSpace(parts[2]), nil
}

// decodeYAML returns the single document of text, nil if there is none.
func decodeYAML(text string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	var doc, second yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, invalidYAML(err.Error())
	}
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		return nil, invalidYAML("deserializing from YAML containing more than one document is not supported")
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	if err := checkNode(doc.Content[0]); err != nil {
		return nil, err
	}
	return doc.Content[0], nil
}

// checkNode applies what serde_yaml rejects and go-yaml's node tree accepts:
// duplicate keys and explicitly tagged scalars that do not fit their tag.
func checkNode(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		seen := map[any]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := resolve(n.Content[i])
			if key.Kind != yaml.ScalarNode {
				continue
			}
			value := scalar(key)
			if seen[value] {
				quoted := key.Value
				if _, ok := value.(string); ok {
					quoted = strconv.Quote(key.Value)
				}
				return invalidYAML("duplicate entry with key " + quoted)
			}
			seen[value] = true
		}
	}
	if huge, ok := scalar(n).(hugeInt); ok {
		return invalidYAML("invalid type: integer `" + string(huge) + "` as 128-bit, expected any YAML value")
	}
	if n.Kind == yaml.ScalarNode && n.Style&yaml.TaggedStyle != 0 {
		valid := true
		switch n.ShortTag() {
		case "!!bool":
			_, valid = plain(n.Value).(bool)
		case "!!int", "!!float":
			_, valid = plain(n.Value).(float64)
		case "!!null":
			valid = plain(n.Value) == nil
		}
		if !valid {
			return invalidYAML("invalid value: string " + strconv.Quote(n.Value) + " for tag " + n.ShortTag())
		}
	}
	for _, child := range n.Content {
		if err := checkNode(child); err != nil {
			return err
		}
	}
	return nil
}

func resolve(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// scalar is the serde_yaml value of n: string, bool, float64 (any number), nil,
// or n itself for a collection.
func scalar(n *yaml.Node) any {
	n = resolve(n)
	if n.Kind != yaml.ScalarNode {
		return n
	}
	const notPlain = yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
	if n.Style&yaml.TaggedStyle != 0 {
		switch tag := n.ShortTag(); {
		case tag == "!!bool" || tag == "!!int" || tag == "!!float" || tag == "!!null":
			return plain(n.Value)
		case !strings.HasPrefix(tag, "!") || strings.HasPrefix(tag, "!!"):
			return n.Value
		}
	}
	if n.Style&notPlain != 0 {
		return n.Value
	}
	return plain(n.Value)
}

// hugeInt is an integer past 64 bits, which serde_yaml's Value refuses.
type hugeInt string

// plain types an unquoted, untagged scalar.
func plain(v string) any {
	switch v {
	case "", "null", "Null", "NULL", "~":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1)
	case ".nan", ".NaN", ".NAN":
		return math.NaN()
	}
	unsigned := v
	negative := false
	if unsigned != "" && (unsigned[0] == '+' || unsigned[0] == '-') {
		negative, unsigned = unsigned[0] == '-', unsigned[1:]
		if unsigned != "" && (unsigned[0] == '+' || unsigned[0] == '-') {
			return v
		}
	}
	digits, base := unsigned, 10
	for prefix, b := range map[string]int{"0x": 16, "0o": 8, "0b": 2} {
		if rest, ok := strings.CutPrefix(unsigned, prefix); ok {
			digits, base = rest, b
		}
	}
	// Leading zeros make a string (YAML 1.2).
	if base == 10 && len(unsigned) > 1 && unsigned[0] == '0' && strings.Trim(unsigned, "0123456789") == "" {
		return v
	}
	if digits != "" && digits[0] != '+' && digits[0] != '-' {
		if n, ok := new(big.Int).SetString(digits, base); ok {
			if negative {
				n.Neg(n) // -0 stays the integer 0, not -0.0
			}
			switch {
			case n.IsUint64() || n.IsInt64():
				f, _ := n.Float64()
				return f
			case !negative && n.BitLen() <= 128 || n.BitLen() <= 127:
				return hugeInt(n.String())
			}
		}
	}
	switch unsigned {
	case ".inf", ".Inf", ".INF":
		if !negative {
			return math.Inf(1)
		}
		return v
	}
	// Go also reads "inf", "nan", "0x1p3" and "1_0", which Rust does not.
	if strings.Trim(unsigned, "0123456789.eE+-") != "" {
		return v
	}
	if f, err := strconv.ParseFloat(unsigned, 64); err == nil {
		if negative {
			f = -f
		}
		return f
	}
	return v
}

// versionString is how a non-string `version` is shown: a number as Rust's f64
// Display, anything else re-serialized as YAML.
func versionString(n *yaml.Node) string {
	switch v := scalar(n).(type) {
	case string:
		return v
	case float64:
		switch {
		case math.IsNaN(v):
			return "NaN"
		case math.IsInf(v, 1):
			return "inf"
		case math.IsInf(v, -1):
			return "-inf"
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	case nil:
		return "null"
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	enc.CompactSeqIndent()
	node := *resolve(n)
	node.Style &^= yaml.FlowStyle
	if enc.Encode(&node) != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}
