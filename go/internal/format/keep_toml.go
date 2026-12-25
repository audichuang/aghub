package format

import (
	"maps"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
)

const tomlServers = "mcp_servers"

// tomlValue is v as one inline value.
func tomlValue(v any) string {
	w := &tomlWriter{}
	w.value(v)
	return w.String()
}

func sameTOML(a, b any) bool { return tomlValue(a) == tomlValue(b) } // NaN too

// entriesByName is the server map of a document, whichever of its two shapes it
// has.
func entriesByName(v any) map[string]any {
	out := map[string]any{}
	switch x := v.(type) {
	case map[string]any:
		out = x
	case []any:
		for _, e := range x {
			if t, ok := e.(map[string]any); ok {
				name, _ := t["name"].(string)
				out[name] = t
			}
		}
	}
	return out
}

func editTOML(old, servers []model.McpServer, original, rewritten string) (string, bool) {
	doc, err := parseTOMLDocument(original, true)
	if err != nil {
		return "", false
	}
	before, err := DecodeTOML(original)
	if err != nil {
		return "", false
	}
	after, err := DecodeTOML(rewritten)
	if err != nil {
		return "", false
	}
	was := entriesByName(before[tomlServers])
	now := maps.Clone(entriesByName(after[tomlServers]))
	for _, s := range servers {
		if !touched(old, s) {
			now[s.Name] = was[s.Name]
		}
	}
	p := newPatch(original)
	switch container := doc.Root.item(tomlServers).(type) {
	case *tomlEditValue:
		if !container.isArray {
			return "", false
		}
		editInlineArray(container, servers, was, now)
		p.put(container.at.from, container.at.to, renderInline(container))
	case *tomlTableList:
		p.serverSections(container, nil, servers, was, now)
	case *TOMLTable:
		if container.inline {
			editInline(container, was, now)
			p.put(container.at.from, container.at.to, renderInline(container))
		} else {
			p.serverSections(nil, container, servers, was, now)
		}
	default:
		_, list := after[tomlServers].([]any)
		for _, s := range servers {
			p.section(len(original), p.serverBlock(s.Name, now[s.Name], list))
		}
	}
	return p.apply()
}

// renameTOML gives a server another name in place, wherever it is written.
func renameTOML(original, from, to string) (string, bool) {
	doc, err := parseTOMLDocument(original, true)
	if err != nil {
		return "", false
	}
	var list []any
	switch container := doc.Root.item(tomlServers).(type) {
	case *tomlTableList:
		for _, t := range container.tables {
			list = append(list, t)
		}
	case *tomlEditValue:
		list = container.elements
	}
	p := newPatch(original)
	for _, e := range list {
		t, ok := e.(*TOMLTable)
		if !ok {
			continue
		}
		if name, _ := t.String("name"); name == from {
			at := t.item("name").(*tomlEditValue).at
			p.put(at.from, at.to, tomlString(to))
		}
	}
	for _, k := range doc.keys {
		if list == nil && slices.Equal(k.path, []string{tomlServers, from}) {
			p.put(k.from, k.to, tomlKey(to))
		}
	}
	text, ok := p.apply()
	return text, ok && len(p.edits) > 0
}

// serverBlock is a new server as [mcp_servers.name], or [[mcp_servers]] in a list.
func (p *patch) serverBlock(name string, entry any, list bool) string {
	w := &tomlWriter{newline: p.newline}
	path := []string{tomlServers}
	if !list {
		path = append(path, tomlKey(name))
	}
	table, ok := entry.(map[string]any)
	p.failed = p.failed || !ok
	w.table(path, table, list)
	return w.String()
}

// section inserts a block of lines set off by blank ones.
func (p *patch) section(at int, block string) {
	if at > p.start && !p.blank(p.lineStart(at-1)) {
		block = p.newline + block
	}
	if at < len(p.src) && !p.blank(at) {
		block += p.newline
	}
	p.insert(at, block)
}

// serverSections edits servers that are not all inside one value: those of list
// or, if that is nil, of table.
func (p *patch) serverSections(list *tomlTableList, table *TOMLTable, servers []model.McpServer, was, now map[string]any) {
	var entries []*tomlPair
	if list != nil {
		for _, t := range list.tables {
			name, _ := t.String("name")
			entries = append(entries, &tomlPair{tomlEditKey{name: name}, t})
		}
	} else {
		entries = table.pairs
	}
	first, last := -1, -1 // where the first removal starts and the last kept server ends
	ends := map[string]int{}
	written := false // servers are lines of [mcp_servers], not sections
	for _, e := range entries {
		name := e.key.name
		if t, ok := e.item.(*TOMLTable); !ok || t.inline || t.dotted {
			written = true
		}
		if _, stays := now[name]; !stays {
			from := p.drop(e, true)
			if first < 0 || from < first {
				first = from
			}
			continue
		}
		ends[name] = p.sectionEnd(e)
		last = max(last, ends[name])
		if sameTOML(was[name], now[name]) {
			continue
		}
		if t, ok := e.item.(*TOMLTable); ok && list != nil {
			p.editTable(t, was[name].(map[string]any), now[name].(map[string]any), nil)
			continue
		}
		var path []string
		if table.dotted {
			path = []string{tomlServers}
		}
		p.failed = p.failed || !p.change(e, was[name], now[name], path)
	}
	for i, s := range servers {
		if _, known := was[s.Name]; known {
			continue
		}
		if written {
			var path []string
			if table.dotted {
				path = []string{tomlServers}
			}
			at, indent := p.body(table)
			p.assign(at, indent, append(path, s.Name), now[s.Name])
			continue
		}
		at := last
		if list != nil {
			// The order of a list is the order of the servers.
			at = -1
			if i > 0 {
				at = ends[servers[i-1].Name]
			}
		}
		switch {
		case at >= 0:
		case first >= 0:
			at = first
		case table != nil && table.at.to > 0:
			at = p.commentsBelow(table.at.to)
		default:
			at = len(p.src)
		}
		p.section(at, p.serverBlock(s.Name, now[s.Name], list != nil))
	}
}

// commentsBelow is the end of the comment lines at at, unless they touch what
// follows and so belong to that.
func (p *patch) commentsBelow(at int) int {
	end := at
	for p.comment(end) {
		end = p.lineEnd(end)
	}
	if end == len(p.src) || p.blank(end) {
		return end
	}
	return at
}

// body is the end of the lines written directly in t, and their indentation;
// -1 when it has no place of its own.
func (p *patch) body(t *TOMLTable) (at int, indent string) {
	at = -1
	if t.at.to > 0 {
		at, indent = t.at.to, p.indent(t.at.from)
	}
	for _, pair := range t.pairs {
		switch x := pair.item.(type) {
		case *TOMLTable:
			if x.dotted {
				if to, in := p.body(x); to > at {
					at, indent = to, in
				}
			}
			if !x.inline {
				continue
			}
		case *tomlTableList:
			continue
		}
		if pair.key.at.to > at {
			at, indent = pair.key.at.to, p.indent(pair.key.at.from)
		}
	}
	return at, indent
}

type tomlPiece struct {
	tomlSpan
	section bool
}

// pieces is every place that writes a part of e, in file order.
func (p *patch) pieces(e *tomlPair) []tomlPiece {
	var out []tomlPiece
	var visit func(pair *tomlPair, covered bool)
	visit = func(pair *tomlPair, covered bool) {
		switch x := pair.item.(type) {
		case *tomlTableList:
			for _, t := range x.tables {
				visit(&tomlPair{item: t}, false)
			}
			return
		case *TOMLTable:
			if x.inline {
				break
			}
			if x.at.to > 0 {
				to, _ := p.body(x)
				out = append(out, tomlPiece{tomlSpan{x.at.lo, x.at.from, to}, true})
				covered = true
			}
			for _, child := range x.pairs {
				visit(child, covered)
			}
			return
		}
		if !covered {
			out = append(out, tomlPiece{pair.key.at, false})
		}
	}
	visit(e, false)
	slices.SortFunc(out, func(a, b tomlPiece) int { return a.from - b.from })
	return out
}

// sectionEnd is where e stops, the comments at its end included.
func (p *patch) sectionEnd(e *tomlPair) int {
	pieces := p.pieces(e)
	last := pieces[len(pieces)-1]
	if last.section {
		return p.commentsBelow(last.to)
	}
	return last.to
}

// drop removes e and returns where that starts. Only a whole server takes the
// comments above it along. Those below stay: they may well be another server,
// commented out.
func (p *patch) drop(e *tomlPair, server bool) int {
	pieces := p.pieces(e)
	first := -1
	for i := 0; i < len(pieces); i++ {
		x := pieces[i]
		for i+1 < len(pieces) && pieces[i+1].lo == x.to {
			i++
			x.to, x.section = pieces[i].to, x.section || pieces[i].section
		}
		from := p.lineStart(x.from)
		if server {
			from = p.commentsAbove(x.lo, from, anyComment)
		}
		if x.section {
			p.cut(x.lo, from, x.to)
			from = p.edits[len(p.edits)-1].from
		} else {
			p.put(from, x.to, "")
		}
		if first < 0 {
			first = from
		}
	}
	return first
}

// assign inserts the line path = v.
func (p *patch) assign(at int, indent string, path []string, v any) {
	if at < 0 {
		p.failed = true
		return
	}
	keys := make([]string, len(path))
	for i, k := range path {
		keys[i] = tomlKey(k)
	}
	p.insert(at, indent+strings.Join(keys, ".")+" = "+tomlValue(v)+p.newline)
}

// change turns e from was into now; false when it was removed instead and has to
// be written as a new line. path is the dotted keys before e's own on its lines.
func (p *patch) change(e *tomlPair, was, now any, path []string) bool {
	table, isMap := now.(map[string]any)
	switch x := e.item.(type) {
	case *tomlEditValue:
		p.put(x.at.from, x.at.to, tomlValue(now))
		return true
	case *TOMLTable:
		switch {
		case x.inline && isMap:
			editInline(x, was.(map[string]any), table)
			p.put(x.at.from, x.at.to, renderInline(x))
			return true
		case x.inline:
			p.put(x.at.from, x.at.to, tomlValue(now))
			return true
		case isMap && x.dotted && len(table) > 0:
			p.editTable(x, was.(map[string]any), table, append(slices.Clip(path), e.key.name))
			return true
		case isMap && !x.dotted:
			p.editTable(x, was.(map[string]any), table, nil)
			return true
		}
	}
	p.drop(e, false)
	return false
}

func (p *patch) editTable(t *TOMLTable, was, now map[string]any, path []string) {
	at, indent := p.body(t)
	var added []string
	for _, e := range t.pairs {
		k := e.key.name
		v, stays := now[k]
		switch {
		case !stays:
			p.drop(e, false)
		case !sameTOML(was[k], v) && !p.change(e, was[k], v, path):
			added = append(added, k)
		}
	}
	for k := range now {
		if !t.Has(k) {
			added = append(added, k)
		}
	}
	slices.Sort(added)
	for _, k := range added {
		p.assign(at, indent, append(slices.Clip(path), k), now[k])
	}
}

// Inline values are changed as toml_edit does, in the parsed document, and
// written back whole.

func renderInline(value any) string {
	empty := ""
	setPrefix(value, &empty)
	setSuffix(value, &empty)
	var b strings.Builder
	writeValue(&b, value, "", "")
	return b.String()
}

func editInline(t *TOMLTable, was, now map[string]any) {
	for _, e := range slices.Clone(t.pairs) {
		k := e.key.name
		v, stays := now[k]
		if !stays {
			i := t.index(k)
			t.trailing = removeSlot(pairSlots(t), i, t.trailing, t.trailingComma)
			t.pairs = slices.Delete(t.pairs, i, i+1)
			continue
		}
		if !sameTOML(was[k], v) {
			e.item = changeInline(e.item, was[k], v)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(now)) {
		if t.Has(k) {
			continue
		}
		e := &tomlPair{tomlEditKey{name: k}, &tomlEditValue{repr: tomlValue(now[k])}}
		slots := pairSlots(t)
		t.pairs = append(t.pairs, e)
		t.trailing = appendSlot(slots, slot{&e.key.leaf.prefix, decorOf(e.item)}, t.trailing, t.trailingComma, " ")
	}
}

func changeInline(item, was, now any) any {
	if x, ok := item.(*TOMLTable); ok {
		if table, ok := now.(map[string]any); ok && (len(table) > 0 || !x.dotted) {
			editInline(x, was.(map[string]any), table)
			return x
		}
	}
	return &tomlEditValue{repr: tomlValue(now), decor: *decorOf(item)}
}

func editInlineArray(list *tomlEditValue, servers []model.McpServer, was, now map[string]any) {
	for i := len(list.elements) - 1; i >= 0; i-- {
		t, ok := list.elements[i].(*TOMLTable)
		if !ok {
			continue
		}
		name, _ := t.String("name")
		if v, stays := now[name]; !stays {
			list.trailing = removeSlot(elementSlots(list), i, list.trailing, list.trailingComma)
			list.elements = slices.Delete(list.elements, i, i+1)
		} else if !sameTOML(was[name], v) {
			list.elements[i] = changeInline(t, was[name], v)
		}
	}
	for _, s := range servers {
		if _, known := was[s.Name]; known {
			continue
		}
		v := &tomlEditValue{repr: tomlValue(now[s.Name])}
		slots := elementSlots(list)
		list.elements = append(list.elements, v)
		list.trailing = appendSlot(slots, slot{&v.decor.prefix, &v.decor}, list.trailing, list.trailingComma, "")
	}
}

// slot is the text around one entry of an inline collection: what comes before
// it, comments of the entry above included, and before the "," or end after it.
type slot struct {
	prefix **string
	value  *tomlDecor
}

func decorOf(item any) *tomlDecor {
	switch x := item.(type) {
	case *tomlEditValue:
		return &x.decor
	case *TOMLTable:
		return &x.decor
	}
	return &tomlDecor{}
}

func pairSlots(t *TOMLTable) (out []slot) {
	for _, e := range t.pairs {
		out = append(out, slot{&e.key.leaf.prefix, decorOf(e.item)})
	}
	return out
}

func elementSlots(list *tomlEditValue) (out []slot) {
	for _, e := range list.elements {
		out = append(out, slot{&decorOf(e).prefix, decorOf(e)})
	}
	return out
}

func textOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// removeSlot hands the text around entry i to its neighbours and returns the
// new text before the closing bracket.
func removeSlot(slots []slot, i int, trailing string, comma bool) string {
	mine := textOf(*slots[i].prefix)
	switch {
	case i+1 < len(slots):
		joined := joinTrivia(mine, textOf(*slots[i+1].prefix), false)
		*slots[i+1].prefix = &joined
	case comma || i == 0:
		return joinTrivia(mine, textOf(slots[i].value.suffix)+trailing, true)
	default:
		joined := joinTrivia(mine, textOf(slots[i].value.suffix), true)
		slots[i-1].value.suffix = &joined
	}
	return trailing
}

// joinTrivia is what is left of the text before and after a removed entry: not
// the comment lines right above it, nor the comment on its own line.
func joinTrivia(before, after string, closing bool) string {
	i, j := strings.IndexByte(before, '\n'), strings.IndexByte(after, '\n')
	if i < 0 && j < 0 {
		if closing {
			return after
		}
		return before
	}
	p := newPatch(before)
	line := p.lineStart(len(before)) // the removed entry's
	kept := ""
	if i >= 0 {
		kept = before[:p.commentsAbove(i+1, line, anyComment)]
	}
	switch {
	case j >= 0:
		return kept + after[j+1:]
	case closing:
		return kept + after
	}
	return kept + before[line:]
}

// appendSlot lays out an entry added after slots, on a line of its own where the
// others are.
func appendSlot(slots []slot, added slot, trailing string, comma bool, pad string) string {
	gap := trailing
	if !comma && len(slots) > 0 {
		last := slots[len(slots)-1].value
		gap = textOf(last.suffix)
		if gap == "" && last.suffix == nil {
			gap = pad
		}
		last.suffix = new(string)
	}
	prefix, closing := " ", gap
	switch i := strings.LastIndexByte(gap, '\n'); {
	case i >= 0:
		indent := "  "
		if len(slots) > 0 {
			above := textOf(*slots[len(slots)-1].prefix)
			indent = above[strings.LastIndexByte(above, '\n')+1:]
		}
		prefix = gap[:i+1] + indent
		closing = "\n" + gap[i+1:]
		if strings.HasSuffix(gap[:i+1], "\r\n") {
			closing = "\r" + closing
		}
	case len(slots) == 0:
		prefix, closing = pad, pad
	}
	*added.prefix = &prefix
	if comma && len(slots) > 0 {
		return closing
	}
	added.value.suffix = &closing
	return ""
}
