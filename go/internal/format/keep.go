package format

import (
	"cmp"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

// keepRest is rewritten, the Rust writer's result, redone as an edit of
// original that touches only the servers that change. It stays rewritten where
// that writer loses nothing, and where the edit would not read back as the same
// configuration.
func keepRest(d *agents.Dialect, servers []model.McpServer, original, rewritten string) string {
	if strings.TrimSpace(original) == "" {
		return rewritten
	}
	old, err := Parse(d, original)
	if err != nil {
		return rewritten
	}
	if len(old) == len(servers) && !slices.ContainsFunc(servers, func(s model.McpServer) bool { return touched(old, s) }) {
		return original
	}
	json := d.Format == agents.JSONMap || d.Format == agents.OpenCodeJSON || d.Format == agents.OpenClawJSON
	if !json && Settled(d, original) {
		return rewritten
	}
	if text := renameFirst(d, old, servers, original); text != original {
		if Same(d, text, rewritten) {
			return text // only the name changed
		}
		original = text
	}
	var edited string
	var ok bool
	switch {
	case json:
		edited, ok = editJSON(d, old, servers, original, rewritten)
	case d.Format == agents.HermesYAML:
		edited, ok = editYAML(old, servers, original, rewritten)
	default:
		edited, ok = editTOML(old, servers, original, rewritten)
	}
	if !ok || !Same(d, edited, rewritten) {
		return rewritten
	}
	return edited
}

// Settled reports whether the Rust writer, changing no server, leaves content
// exactly as it is.
func Settled(d *agents.Dialect, content string) bool {
	servers, err := Parse(d, content)
	if err != nil {
		return false
	}
	same, err := rewrite(d, servers, content)
	return err == nil && same == content
}

// Same reports whether two configs hold the same servers and the same values
// everywhere else. It compares what the Rust writer makes of each, so what only
// that writer normalizes (a missing "enabled", say) is no difference.
func Same(d *agents.Dialect, a, b string) bool {
	x, err := normalForm(d, a)
	if err != nil {
		return false
	}
	y, err := normalForm(d, b)
	return err == nil && jsonc.Equal(x, y)
}

func normalForm(d *agents.Dialect, content string) (any, error) {
	servers, err := Parse(d, content)
	if err != nil {
		return nil, err
	}
	text, err := rewrite(d, servers, content)
	if err != nil {
		return nil, err
	}
	switch d.Format {
	case agents.CodexTOML, agents.GrokTOML, agents.MistralTOML:
		return text, nil // written with sorted keys
	case agents.HermesYAML:
		root, err := serdeyaml.Parse(text)
		if err != nil {
			return nil, err
		}
		sortYAML(root)
		return yamlText(root), nil
	}
	return jsonc.Parse(text)
}

// touched reports whether server s differs from the one of its name in old.
func touched(old []model.McpServer, s model.McpServer) bool {
	i := slices.IndexFunc(old, func(o model.McpServer) bool { return o.Name == s.Name })
	return i < 0 || !Equal(old[i], s)
}

// renameFirst is original with the new name already in place if servers renames
// one, so that the rest is a change like any other. It is original as it was
// where the name cannot be changed alone: then the server is removed and added.
func renameFirst(d *agents.Dialect, old, servers []model.McpServer, original string) string {
	missing := func(in, from []model.McpServer) int {
		return slices.IndexFunc(from, func(s model.McpServer) bool {
			return !slices.ContainsFunc(in, func(o model.McpServer) bool { return o.Name == s.Name })
		})
	}
	gone, fresh := missing(servers, old), missing(old, servers)
	if len(old) != len(servers) || gone < 0 {
		return original
	}
	from, to := old[gone].Name, servers[fresh].Name
	var text string
	var ok bool
	switch d.Format {
	case agents.JSONMap, agents.OpenCodeJSON, agents.OpenClawJSON:
		text, ok = jsonc.RenameCommented(original, jsonPath(d), from, to)
	case agents.HermesYAML:
		text, ok = renameYAML(original, from, to)
	default:
		text, ok = renameTOML(original, from, to)
	}
	if !ok {
		return original
	}
	want := slices.Clone(old)
	want[gone].Name = to
	got, err := Parse(d, text)
	if err != nil || len(got) != len(want) || slices.ContainsFunc(got, func(s model.McpServer) bool { return touched(want, s) }) {
		return original
	}
	return text
}

func jsonPath(d *agents.Dialect) []string {
	switch d.Format {
	case agents.OpenCodeJSON:
		return []string{"mcp"}
	case agents.OpenClawJSON:
		return []string{"mcp", "servers"}
	}
	return strings.Split(d.ServerKey, ".")
}

func editJSON(d *agents.Dialect, old, servers []model.McpServer, original, rewritten string) (string, bool) {
	path := jsonPath(d)
	have, err := jsonc.Parse(original)
	if err != nil {
		return "", false
	}
	want, err := jsonc.Parse(rewritten)
	if err != nil {
		return "", false
	}
	was, _ := nested(have, strings.Join(path, "."))
	now, _ := nested(want, strings.Join(path, "."))
	next, ok := now.(*jsonc.Object)
	if !ok {
		return "", false
	}
	if before, ok := was.(*jsonc.Object); ok {
		for _, s := range servers {
			if v, ok := before.Get(s.Name); ok && !touched(old, s) {
				next.Set(s.Name, v)
			}
		}
	}
	root, ok := have.(*jsonc.Object)
	if !ok {
		return "", false
	}
	at := root
	for _, key := range path[:len(path)-1] {
		v, ok := at.Get(key)
		if !ok {
			v = jsonc.NewObject()
			at.Set(key, v)
		}
		if at, ok = v.(*jsonc.Object); !ok {
			return "", false
		}
	}
	at.Set(path[len(path)-1], next)
	out, err := jsonc.Edit(original, root, path...)
	return out, err == nil
}

// patch collects replacements in src. Offsets are always those of src.
type patch struct {
	src, newline string
	start        int // after a byte order mark
	edits        []splice
	failed       bool
}

type splice struct {
	from, to int
	text     string
}

func newPatch(src string) *patch {
	p := &patch{src: src, newline: "\n"}
	if i := strings.IndexByte(src, '\n'); i > 0 && src[i-1] == '\r' {
		p.newline = "\r\n"
	}
	if strings.HasPrefix(src, "\ufeff") {
		p.start = 3
	}
	return p
}

func (p *patch) put(from, to int, text string) { p.edits = append(p.edits, splice{from, to, text}) }

// apply is false when two replacements overlap.
func (p *patch) apply() (string, bool) {
	// What is inserted where a removal starts goes before it.
	slices.SortStableFunc(p.edits, func(a, b splice) int { return cmp.Or(a.from-b.from, a.to-b.to) })
	var b strings.Builder
	at := 0
	for _, e := range p.edits {
		if e.from < at {
			return "", false
		}
		b.WriteString(p.src[at:e.from] + e.text)
		at = e.to
	}
	return b.String() + p.src[at:], !p.failed
}

func (p *patch) lineStart(at int) int {
	return max(p.start, strings.LastIndexByte(p.src[:at], '\n')+1)
}

// lineEnd is after the line break that ends the line of at.
func (p *patch) lineEnd(at int) int {
	if i := strings.IndexByte(p.src[at:], '\n'); i >= 0 {
		return at + i + 1
	}
	return len(p.src)
}

// indent is the text before at on its line; at must be the first thing there.
func (p *patch) indent(at int) string {
	text := p.src[p.lineStart(at):at]
	if strings.TrimLeft(text, " \t") != "" {
		p.failed = true
	}
	return text
}

// line is the line starting at at, without the blanks around it.
func (p *patch) line(at int) string { return strings.TrimSpace(p.src[at:p.lineEnd(at)]) }

func (p *patch) blank(at int) bool   { return at < len(p.src) && p.line(at) == "" }
func (p *patch) comment(at int) bool { return at < len(p.src) && strings.HasPrefix(p.line(at), "#") }

// commentsAbove is where the comment lines that touch the line at at start,
// none before lo. own refuses a comment line that is not at's.
func (p *patch) commentsAbove(lo, at int, own func(int) bool) int {
	for at > lo {
		above := p.lineStart(at - 1)
		if !p.comment(above) || !own(above) {
			break
		}
		at = above
	}
	return at
}

func anyComment(int) bool { return true }

// cut removes whole lines, along with the blank lines that would double up.
func (p *patch) cut(lo, from, to int) {
	next := to
	for p.blank(next) {
		next = p.lineEnd(next)
	}
	switch {
	case next == len(p.src):
		for from > lo && p.blank(p.lineStart(from-1)) {
			from = p.lineStart(from - 1)
		}
	case from == p.start || from > lo && p.blank(p.lineStart(from-1)):
		to = next
	}
	p.put(from, to, "")
}

// insert puts whole lines at the line start at, or at the end of the file.
func (p *patch) insert(at int, lines string) {
	if at > p.start && p.src[at-1] != '\n' {
		lines = p.newline + strings.TrimSuffix(lines, p.newline)
	}
	p.put(at, at, lines)
}
