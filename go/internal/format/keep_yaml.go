package format

import (
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

func yamlText(n *serdeyaml.Node) string {
	text, err := serdeyaml.Marshal(n)
	if err != nil {
		return "\x00" // nothing else is spelled so
	}
	return text
}

func sameYAML(a, b *serdeyaml.Node) bool { return yamlText(a) == yamlText(b) }

// sortYAML orders the keys of every mapping.
func sortYAML(n *serdeyaml.Node) {
	for _, child := range n.Content {
		sortYAML(child)
	}
	if n.Kind == serdeyaml.Mapping {
		pairs := slices.Collect(slices.Chunk(n.Content, 2))
		slices.SortFunc(pairs, func(a, b []*serdeyaml.Node) int {
			return strings.Compare(yamlText(a[0]), yamlText(b[0]))
		})
		n.Content = slices.Concat(pairs...)
	}
}

// yamlFind is the value under a key equal to key.
func yamlFind(m, key *serdeyaml.Node) *serdeyaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if sameYAML(m.Content[i], key) {
			return m.Content[i+1]
		}
	}
	return nil
}

// blockMapping reports whether the entries of n each start a line at at.
func blockMapping(n *serdeyaml.Node, at *serdeyaml.Place) bool {
	return n.Kind == serdeyaml.Mapping && at.Block && len(n.Content) > 0 && len(n.Content) == len(at.Content)
}

func editYAML(old, servers []model.McpServer, original, rewritten string) (string, bool) {
	root, err := serdeyaml.Parse(original)
	if err != nil {
		return "", false
	}
	after, err := serdeyaml.Parse(rewritten)
	if err != nil {
		return "", false
	}
	key := serdeyaml.String("mcp_servers")
	now := yamlFind(after, key)
	at := serdeyaml.Layout(original)
	if at == nil || !blockMapping(root, at) {
		return "", false
	}
	p := newPatch(original)
	for i := 0; i+1 < len(root.Content); i += 2 {
		if !sameYAML(root.Content[i], key) {
			continue
		}
		if value := root.Content[i+1]; blockMapping(value, at.Content[i+1]) {
			p.yamlServers(at.Content[i], value, at.Content[i+1], old, servers, now)
		} else {
			p.yamlReplace(root.Content[i], at.Content[i], at.Content[i+1], now)
		}
		return p.apply()
	}
	// After the comments at the end of the file too, unless "..." follows.
	end := p.nextLine(at.End)
	for p.blank(end) || p.comment(end) {
		end = p.lineEnd(end)
	}
	if end < len(original) {
		end = p.nextLine(at.End)
	}
	p.insert(end, p.yamlLines(p.indent(at.Content[0].Start), key, now))
	return p.apply()
}

// renameYAML gives a server another name in place.
func renameYAML(original, from, to string) (string, bool) {
	root, err := serdeyaml.Parse(original)
	at := serdeyaml.Layout(original)
	if err != nil || at == nil {
		return "", false
	}
	child := func(n *serdeyaml.Node, at *serdeyaml.Place, name string) int {
		if n.Kind != serdeyaml.Mapping || len(n.Content) != len(at.Content) {
			return -1
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if sameYAML(n.Content[i], serdeyaml.String(name)) {
				return i
			}
		}
		return -1
	}
	i := child(root, at, "mcp_servers")
	if i < 0 {
		return "", false
	}
	servers := at.Content[i+1]
	j := child(root.Content[i+1], servers, from)
	if j < 0 {
		return "", false
	}
	name := strings.TrimSuffix(yamlText(serdeyaml.String(to)), "\n")
	return original[:servers.Content[j].Start] + name + original[servers.Content[j].End:], !strings.Contains(name, "\n")
}

// nextLine is the first line start from at on. A block scalar already ends on one.
func (p *patch) nextLine(at int) int {
	if at > p.start && p.src[at-1] == '\n' {
		return at
	}
	return p.lineEnd(at)
}

// lineBreak is where the line break of at's line starts.
func (p *patch) lineBreak(at int) int {
	return at + len(strings.TrimRight(p.src[at:p.lineEnd(at)], "\r\n"))
}

// yamlLines is the entry key: value as whole lines.
func (p *patch) yamlLines(indent string, key, value *serdeyaml.Node) string {
	text, err := serdeyaml.Marshal(&serdeyaml.Node{Kind: serdeyaml.Mapping, Content: []*serdeyaml.Node{key, value}})
	if err != nil {
		p.failed = true
	}
	var b strings.Builder
	for line := range strings.Lines(text) {
		if line != "\n" {
			b.WriteString(indent)
		}
		b.WriteString(strings.TrimSuffix(line, "\n") + p.newline)
	}
	return b.String()
}

// yamlReplace gives the key at keyAt another value, keeping the comment on its
// line.
func (p *patch) yamlReplace(key *serdeyaml.Node, keyAt, at *serdeyaml.Place, value *serdeyaml.Node) {
	colon := keyAt.End + strings.IndexByte(p.src[keyAt.End:], ':') + 1
	name := strings.TrimSuffix(yamlText(key), "\n") + ":"
	text, ok := strings.CutPrefix(p.yamlLines(p.indent(keyAt.Start), key, value), p.indent(keyAt.Start)+name)
	if !ok || colon == 0 || at.Start < colon {
		p.failed = true
		return
	}
	text = strings.TrimSuffix(text, p.newline)
	// The first line keeps its comment; of the others nothing stays.
	first := p.lineBreak(colon)
	end := p.lineBreak(at.End)
	if at.End > colon && p.src[at.End-1] == '\n' {
		end = max(first, p.lineBreak(p.lineStart(at.End-1)))
	}
	head, body := text, ""
	if i := strings.Index(text, p.newline); i >= 0 {
		head, body = text[:i], text[i:]
	}
	if at.Start < first {
		// A block scalar's header may be followed by a comment, which goes with it.
		p.put(colon, min(at.End, first), head)
	} else {
		p.put(colon, colon, head)
	}
	p.put(first, max(first, end), body)
}

// yamlEntry changes the mapping n at at into now.
func (p *patch) yamlEntry(n *serdeyaml.Node, at *serdeyaml.Place, now *serdeyaml.Node) {
	indent, end := p.indent(at.Content[0].Start), p.nextLine(at.End)
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value, keyAt, valueAt := n.Content[i], n.Content[i+1], at.Content[i], at.Content[i+1]
		next := yamlFind(now, key)
		switch {
		case next == nil:
			p.indent(keyAt.Start)
			p.put(p.lineStart(keyAt.Start), p.nextLine(max(keyAt.End, valueAt.End)), "")
		case sameYAML(value, next):
		case blockMapping(value, valueAt) && next.Kind == serdeyaml.Mapping && len(next.Content) > 0:
			p.yamlEntry(value, valueAt, next)
		default:
			p.yamlReplace(key, keyAt, valueAt, next)
		}
	}
	for i := 0; i+1 < len(now.Content); i += 2 {
		if yamlFind(n, now.Content[i]) == nil {
			p.insert(end, p.yamlLines(indent, now.Content[i], now.Content[i+1]))
		}
	}
}

// yamlServers edits the entries of mcp_servers, a block mapping.
func (p *patch) yamlServers(keyAt *serdeyaml.Place, n *serdeyaml.Node, at *serdeyaml.Place, old, servers []model.McpServer, now *serdeyaml.Node) {
	indent := p.indent(at.Content[0].Start)
	// A comment indented deeper than the names is inside the server above it.
	inside := func(at int) bool {
		line := p.src[at:p.lineEnd(at)]
		return len(line)-len(strings.TrimLeft(line, " ")) > len(indent)
	}
	lo := p.lineEnd(keyAt.End)
	first, last := -1, -1
	for i := 0; i+1 < len(n.Content); i += 2 {
		name, nameAt, valueAt := n.Content[i], at.Content[i], at.Content[i+1]
		end := p.nextLine(max(nameAt.End, valueAt.End))
		for next := end; p.blank(next) || p.comment(next) && inside(next); {
			comment := p.comment(next)
			if next = p.lineEnd(next); comment {
				end = next
			}
		}
		j := slices.IndexFunc(servers, func(s model.McpServer) bool { return s.Name == name.Value })
		switch entry := yamlFind(now, name); {
		case j < 0:
			p.indent(nameAt.Start)
			from := p.commentsAbove(lo, p.lineStart(nameAt.Start), func(at int) bool { return !inside(at) })
			p.cut(lo, from, end)
			if first < 0 {
				first = p.edits[len(p.edits)-1].from
			}
		default:
			last = end
			if !touched(old, servers[j]) {
				break
			}
			if blockMapping(n.Content[i+1], valueAt) {
				p.yamlEntry(n.Content[i+1], valueAt, entry)
			} else {
				p.yamlReplace(name, nameAt, valueAt, entry)
			}
		}
		lo = end
	}
	if last < 0 {
		last = first
		if len(servers) == 0 {
			colon := keyAt.End + strings.IndexByte(p.src[keyAt.End:], ':') + 1
			p.put(colon, colon, " {}")
		}
	}
	for _, s := range servers {
		if name := serdeyaml.String(s.Name); yamlFind(n, name) == nil {
			p.insert(last, p.yamlLines(indent, name, yamlFind(now, name)))
		}
	}
}
