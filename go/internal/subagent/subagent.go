// Package subagent reads and renders sub-agent definition files: markdown with
// YAML frontmatter, flat or one directory per agent, and Codex's TOML.
package subagent

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

// Load reads the sub-agents of one scope, sorted by name. An agent or scope
// without sub-agents, and a missing directory, read as none.
func Load(d *agents.Descriptor, root string, scope model.ResourceScope) ([]model.SubAgent, error) {
	dir := d.SubAgentDir(root, scope)
	if dir == "" {
		return nil, nil
	}
	f := d.SubAgents.Format
	if f.TOML {
		return loadCodex(dir), nil
	}
	if scope == model.ProjectOnly && ensureWithin(dir, root) != nil {
		return nil, nil
	}
	return loadMarkdown(dir, f)
}

func atPath(path string, err error) error {
	return &model.Error{Code: model.CodeIO, Message: "IO error: " + paths.Native(path) + ": " + model.IOMessage(err)}
}

func loadMarkdown(dir string, f agents.SubAgentFormat) ([]model.SubAgent, error) {
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, atPath(dir, err)
	case !info.IsDir():
		return nil, nil
	}
	entries, err := paths.ReadDir(dir)
	if err != nil {
		return nil, atPath(dir, err)
	}
	var out []model.SubAgent
	for _, entry := range entries {
		name := entry.Name()
		if !utf8.ValidString(name) {
			continue
		}
		file := paths.Join(dir, name)
		if f.NestedFile != "" {
			if !entry.IsDir() {
				continue
			}
			file = paths.Join(file, f.NestedFile)
		} else {
			var ok bool
			if name, ok = strings.CutSuffix(name, f.Suffix); !ok || name == "" {
				continue
			}
		}
		info, err := os.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, atPath(file, err)
		} else if !info.Mode().IsRegular() {
			continue
		}
		content, err := paths.ReadText(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, atPath(file, err)
		}
		agent := Parse(content, name)
		// The plain ".md" layout is the only one whose file name may differ
		// from the agent's name.
		if f.NestedFile != "" || f.Suffix != ".md" {
			agent.Name = name
		}
		agent.SourcePath = &file
		out = append(out, agent)
	}
	slices.SortStableFunc(out, func(a, b model.SubAgent) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

const bom = "\uFEFF"

// split cuts the frontmatter between "---" lines from the body.
func split(content string) (front, body string, ok bool) {
	rest, ok := strings.CutPrefix(content, "---\n")
	if !ok {
		rest, ok = strings.CutPrefix(content, "---\r\n")
	}
	if !ok {
		return "", content, false
	}
	front, body, ok = strings.Cut(rest, "\n---")
	if !ok {
		return "", content, false
	}
	if rest, ok := strings.CutPrefix(body, "\r\n"); ok {
		return front, rest, true
	}
	return front, strings.TrimPrefix(body, "\n"), true
}

// Parse reads a markdown definition. One whose frontmatter cannot be read is
// all instruction.
func Parse(content, fallbackName string) model.SubAgent {
	agent, _ := parse(content, fallbackName)
	return agent
}

// parse is Parse that also reports whether there was frontmatter it could read.
func parse(content, fallbackName string) (model.SubAgent, bool) {
	content = strings.TrimPrefix(content, bom)
	agent := model.SubAgent{Name: fallbackName, Instruction: &content}
	front, body, ok := split(content)
	if !ok {
		return agent, false
	}
	name, description, extra, ok := frontmatter(front)
	if !ok {
		return agent, false
	}
	if name != "" {
		agent.Name = name
	}
	agent.Description, agent.Instruction, agent.ExtraFrontmatter = description, &body, extra
	return agent, true
}

// frontmatter reads the mapping the Rust struct deserializes: "name" and
// "description" take any scalar's text whatever its tag, and every other key is
// buffered, where a custom tag or an unrepresentable number fails the file.
func frontmatter(front string) (name string, description *string, extra *serdeyaml.Node, ok bool) {
	decoder := serdeyaml.NewDecoder(front)
	decoder.Plain = true
	seen := map[string]bool{}
	err := decoder.Struct(func(key string) (err error) {
		if seen[key] {
			return errors.New("duplicate field")
		}
		seen[key] = true
		switch key {
		case "name":
			name, err = decoder.Text()
		case "description":
			description, err = decoder.OptionalText()
		default:
			var value *serdeyaml.Node
			value, err = decoder.Value(key, 1)
			if extra == nil {
				extra = serdeyaml.NewMapping()
			}
			extra.Content = append(extra.Content, serdeyaml.String(key), value)
		}
		return err
	})
	if err != nil {
		return "", nil, nil, false
	}
	return name, description, extra, true
}

// Render is the markdown file of an agent: name, description, then the
// frontmatter keys aghub does not model.
func Render(a model.SubAgent) (string, error) {
	front := serdeyaml.NewMapping()
	serdeyaml.Set(front, "name", serdeyaml.String(a.Name))
	if a.Description != nil {
		serdeyaml.Set(front, "description", serdeyaml.String(*a.Description))
	}
	if a.ExtraFrontmatter != nil {
		front.Content = append(front.Content, a.ExtraFrontmatter.Content...)
	}
	body := "\n# " + a.Name + "\n\n"
	if a.Instruction != nil {
		body = *a.Instruction
	}
	text, err := serdeyaml.Marshal(front)
	if err != nil {
		return "", model.InvalidConfig("YAML error: " + err.Error())
	}
	return "---\n" + text + "---\n" + body, nil
}

// ── Codex ───────────────────────────────────────────────────────────────────

// loadCodex never fails: what cannot be read or parsed is skipped.
func loadCodex(dir string) []model.SubAgent {
	entries, _ := paths.ReadDir(dir)
	var out []model.SubAgent
	for _, entry := range entries {
		name := entry.Name()
		stem, ok := strings.CutSuffix(name, ".toml")
		if !ok || stem == "" || !entry.Type().IsRegular() {
			continue
		}
		file := paths.Join(dir, name)
		content, err := paths.ReadText(file)
		if err != nil {
			continue
		}
		table, err := format.DecodeTOML(content)
		if err != nil {
			continue
		}
		agent := model.SubAgent{Name: stem, SourcePath: &file}
		if s, _ := table["name"].(string); s != "" {
			agent.Name = s
		}
		if s, ok := table["description"].(string); ok {
			agent.Description = &s
		}
		if s, ok := table["developer_instructions"].(string); ok {
			agent.Instruction = &s
		}
		out = append(out, agent)
	}
	slices.SortStableFunc(out, func(a, b model.SubAgent) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// RenderCodex is the TOML file of an agent, keeping the other keys of the
// current one ("" when there is none).
func RenderCodex(a model.SubAgent, original string) string {
	table, err := format.DecodeTOML(original)
	if err != nil {
		table = map[string]any{}
	}
	table["name"] = a.Name
	set := func(key string, v *string) {
		if v == nil {
			delete(table, key)
		} else {
			table[key] = *v
		}
	}
	set("description", a.Description)
	set("developer_instructions", a.Instruction)
	return format.EncodeTOML(table, true)
}
