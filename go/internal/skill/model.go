package skill

// SourceKind says where a Skill was parsed from.
type SourceKind int

// The source kinds.
const (
	SourceSkillMD SourceKind = iota
	SourceDirectory
	SourceSkillFile
	SourceZipFile
)

// Source is the kind and path of a parsed Skill.
type Source struct {
	Kind SourceKind
	Path string
}

// Skill is a parsed skill. Name and Description are required.
type Skill struct {
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	License       *string `json:"license,omitempty"`
	Compatibility *string `json:"compatibility,omitempty"`
	AllowedTools  *string `json:"allowed-tools,omitempty"`
	Author        *string `json:"author,omitempty"`
	Version       *string `json:"version,omitempty"`
	// Content is the markdown body of SKILL.md.
	Content string `json:"-"`
	Source  Source `json:"-"`
	// Files under scripts/, references/ and assets/.
	Scripts    []string `json:"scripts,omitempty"`
	References []string `json:"references,omitempty"`
	Assets     []string `json:"assets,omitempty"`
}

// New is a skill with only a name and a description.
func New(name, description string) Skill { return Skill{Name: name, Description: description} }

// AllResources is scripts, references and assets together.
func (s *Skill) AllResources() []string {
	return append(append(append([]string{}, s.Scripts...), s.References...), s.Assets...)
}

// HasResources reports whether there is any resource file.
func (s *Skill) HasResources() bool { return len(s.AllResources()) > 0 }

// Properties is the frontmatter the Agent Skills spec defines.
type Properties struct {
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	License       *string `json:"license,omitempty"`
	Compatibility *string `json:"compatibility,omitempty"`
	AllowedTools  *string `json:"allowed-tools,omitempty"`
}

// Properties returns the spec fields of s.
func (s *Skill) Properties() Properties {
	return Properties{s.Name, s.Description, s.License, s.Compatibility, s.AllowedTools}
}
