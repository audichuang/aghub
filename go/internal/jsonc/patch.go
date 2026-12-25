package jsonc

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// A port of the parts of jsonc-parser's concrete syntax tree that aghub's
// patching reaches. Its placement of commas, newlines and indentation is
// observable, so the steps follow the original closely.

type node struct {
	kind   kind
	text   string // leaves only
	parent *node
	kids   []*node
}

func leaf(k kind, text string) *node { return &node{kind: k, text: text} }

func punct(c string) *node { return leaf(kPunct, c) }

func (n *node) trivia() bool  { return n.kind == kSpace || n.kind == kNewline || n.kind == kComment }
func (n *node) literal() bool { return n.kind >= kString && n.kind <= kNull }
func (n *node) container() bool {
	return n.kind <= kProp
}
func (n *node) is(c string) bool { return n.kind == kPunct && n.text == c }
func (n *node) index() int       { return slices.Index(n.parent.kids, n) }
func (n *node) after() []*node {
	if n.parent == nil {
		return nil
	}
	return n.parent.kids[n.index()+1:]
}
func (n *node) before() []*node { // nearest first
	if n.parent == nil {
		return nil
	}
	out := slices.Clone(n.parent.kids[:n.index()])
	slices.Reverse(out)
	return out
}

func (n *node) add(children ...*node) {
	for _, c := range children {
		c.parent = n
		n.kids = append(n.kids, c)
	}
}

// insert places children at *i, or appends when i is nil.
func (n *node) insert(i *int, children ...*node) {
	if i == nil {
		n.add(children...)
		return
	}
	for _, c := range children {
		c.parent = n
		n.kids = slices.Insert(n.kids, *i, c)
		*i++
	}
}

func (n *node) removeRaw() {
	if n.parent != nil {
		i := n.index()
		n.parent.kids = slices.Delete(n.parent.kids, i, i+1)
		n.parent = nil
	}
}

func (n *node) write(b *strings.Builder) {
	b.WriteString(n.text)
	for _, c := range n.kids {
		c.write(b)
	}
}

// ── parsing ─────────────────────────────────────────────────────────────────

// space splits the text between two tokens into whitespace and newlines.
func (n *node) space(text string) {
	last := 0
	flush := func(to int) {
		if to > last {
			n.add(leaf(kSpace, text[last:to]))
		}
	}
	for i := 0; i < len(text); i++ {
		if text[i] != '\r' && text[i] != '\n' {
			continue
		}
		flush(i)
		end := i + 1
		if text[i] == '\r' && end < len(text) && text[end] == '\n' {
			end++
		}
		n.add(leaf(kNewline, text[i:end]))
		last, i = end, end-1
	}
	flush(len(text))
}

// parseTree builds the tree of a document already known to be valid JSONC.
func parseTree(text string) (*node, error) {
	p := &parser{text: text}
	var tokens []token
	for {
		t, err := p.raw()
		if err != nil {
			return nil, err
		}
		if t.kind == kEOF {
			break
		}
		tokens = append(tokens, t)
	}
	root := &node{kind: kRoot}
	i, end := 0, 0
	// trivia adds the comments and whitespace before the next real token.
	trivia := func(n *node) (token, bool) {
		for i < len(tokens) && tokens[i].kind == kComment {
			t := tokens[i]
			n.space(text[end:t.start])
			n.add(leaf(kComment, text[t.start:t.end]))
			i, end = i+1, t.end
		}
		if i == len(tokens) {
			n.space(text[end:])
			end = len(text)
			return token{}, false
		}
		n.space(text[end:tokens[i].start])
		end = tokens[i].start
		return tokens[i], true
	}
	take := func() string {
		t := tokens[i]
		i, end = i+1, t.end
		return text[t.start:t.end]
	}
	var value func(parent *node, t token)
	value = func(parent *node, t token) {
		if t.kind != kPunct {
			parent.add(leaf(t.kind, take()))
			return
		}
		n := &node{kind: kObject}
		closer := "}"
		if text[t.start] == '[' {
			n.kind, closer = kArray, "]"
		}
		parent.add(n)
		n.add(punct(take()))
		for {
			t, ok := trivia(n)
			if !ok {
				return
			}
			switch s := text[t.start:t.end]; {
			case s == closer:
				n.add(punct(take()))
				return
			case s == ",":
				n.add(punct(take()))
			case n.kind == kArray:
				value(n, t)
			default:
				prop := &node{kind: kProp}
				n.add(prop)
				prop.add(leaf(t.kind, take()))
				colon, _ := trivia(prop)
				prop.add(punct(text[colon.start:colon.end]))
				i, end = i+1, colon.end
				v, _ := trivia(prop)
				value(prop, v)
			}
		}
	}
	if t, ok := trivia(root); ok {
		value(root, t)
		trivia(root)
	}
	return root, nil
}

// ── queries ─────────────────────────────────────────────────────────────────

func (n *node) value() *node { // of the root
	for _, c := range n.kids {
		if !c.trivia() {
			return c
		}
	}
	return nil
}

func (n *node) propValue() *node {
	seen := false
	for _, c := range n.kids {
		switch {
		case c.is(":"):
			seen = true
		case seen && (c.literal() || c.kind == kObject || c.kind == kArray):
			return c
		}
	}
	return nil
}

func (n *node) elements() []*node {
	var out []*node
	for _, c := range n.kids {
		if !c.trivia() && c.kind != kPunct {
			out = append(out, c)
		}
	}
	return out
}

func decodeString(raw string) string {
	s, _ := (&parser{text: raw}).str()
	return s
}

func (n *node) name() string {
	k := n.kids[0]
	if k.kind == kString {
		return decodeString(k.text)
	}
	return k.text
}

func (n *node) property(name string) *node {
	for _, p := range n.elements() {
		if p.name() == name {
			return p
		}
	}
	return nil
}

func (n *node) toValue() any {
	switch n.kind {
	case kString:
		return decodeString(n.text)
	case kNumber:
		// Comparing, Rust reads -0 as serde_json does (a float); its typed read
		// of the same file yields the integer 0.
		if n.text == "-0" {
			return Number("-0.0")
		}
		v, ok := number(n.text)
		if !ok {
			return n.text
		}
		return v
	case kBool:
		return n.text == "true"
	case kArray:
		out := []any{}
		for _, e := range n.elements() {
			out = append(out, e.toValue())
		}
		return out
	case kObject:
		o := NewObject()
		for _, p := range n.elements() {
			o.Set(p.name(), p.propValue().toValue())
		}
		return o
	}
	return nil
}

func (n *node) trailingComma() *node {
	for _, s := range n.after() {
		if s.container() || s.literal() {
			return nil
		}
		if s.kind == kPunct {
			if s.text == "," {
				return s
			}
			return nil
		}
	}
	return nil
}

func (n *node) indentText() (string, bool) {
	text, ok := "", false
	for _, s := range n.before() {
		switch s.kind {
		case kNewline:
			return text, ok
		case kSpace:
			text, ok = s.text+text, true
		case kComment:
			text, ok = "", false
		default:
			return "", false
		}
	}
	return text, ok
}

func usesTrailingCommas(n *node) bool {
	if !n.container() {
		return false
	}
	queue := []*node{n}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if (c.kind == kObject || c.kind == kArray) &&
			slices.ContainsFunc(c.kids, func(k *node) bool { return k.kind == kSpace }) {
			if e := c.elements(); len(e) > 0 {
				return e[len(e)-1].trailingComma() != nil
			}
		}
		for _, k := range c.kids {
			if k.container() {
				queue = append(queue, k)
			}
		}
	}
	return false
}

func (n *node) root() *node {
	for n.parent != nil {
		n = n.parent
	}
	return n
}

func newlineKind(root *node) string {
	queue := []*node{root}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		for _, k := range c.kids {
			if k.container() {
				queue = append(queue, k)
			} else if k.kind == kNewline {
				return k.text
			}
		}
	}
	return "\n"
}

type indents struct{ current, single string }

func (i indents) deeper() indents { return indents{i.current + i.single, i.single} }

func computeIndents(n *node) indents {
	level := 0
	stored, has := n.indentText()
	a := n.parent
	for a != nil && a.kind == kProp {
		a = a.parent
	}
	for ; a != nil && a.kind != kRoot; a = a.parent {
		if a.parent != nil && a.parent.kind == kProp {
			continue
		}
		level++
		text, ok := a.indentText()
		switch {
		case !ok:
			has = false
		case !has:
			stored, has = text, true
		default:
			if single, found := strings.CutPrefix(stored, text); found {
				return indents{stored + strings.Repeat(single, level-1), single}
			}
			has = false
		}
	}
	if text, ok := n.indentText(); ok && level == 1 {
		return indents{text, text}
	}
	if v := n.root().value(); v != nil {
		for _, c := range v.kids {
			if single, ok := c.indentText(); ok {
				return indents{strings.Repeat(single, level), single}
			}
		}
	}
	return indents{strings.Repeat("  ", level), "  "}
}

// ── editing ─────────────────────────────────────────────────────────────────

type style struct {
	newline  string
	trailing bool
}

func nonEmptyContainer(v any) bool {
	switch x := v.(type) {
	case []any:
		return len(x) > 0
	case *Object:
		return x.Len() > 0
	}
	return false
}

func multiline(v any) bool {
	switch x := v.(type) {
	case []any:
		return slices.ContainsFunc(x, nonEmptyContainer)
	case *Object:
		return x.Len() > 0
	}
	return false
}

// escape is jsonc-parser's string writer.
func escape(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range s {
		switch c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if unicode.IsControl(c) {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteRune(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func (n *node) insertValue(at *int, v any, st style, ind indents) {
	switch x := v.(type) {
	case nil:
		n.insert(at, leaf(kNull, "null"))
	case bool:
		n.insert(at, leaf(kBool, fmt.Sprint(x)))
	case Number:
		n.insert(at, leaf(kNumber, string(x)))
	case string:
		n.insert(at, leaf(kString, escape(x)))
	case []any:
		a := &node{kind: kArray}
		n.insert(at, a)
		a.add(punct("["))
		broken := multiline(x)
		for i, e := range x {
			if broken {
				a.add(leaf(kNewline, st.newline), leaf(kSpace, ind.deeper().current))
			}
			a.insertValue(nil, e, st, ind.deeper())
			if st.trailing && broken || i < len(x)-1 {
				a.add(punct(","))
				if !broken {
					a.add(leaf(kSpace, " "))
				}
			}
		}
		if broken {
			a.add(leaf(kNewline, st.newline), leaf(kSpace, ind.current))
		}
		a.add(punct("]"))
	case *Object:
		o := &node{kind: kObject}
		n.insert(at, o)
		o.add(punct("{"))
		for i, k := range x.keys {
			o.add(leaf(kNewline, st.newline), leaf(kSpace, ind.deeper().current))
			o.insertProp(nil, k, x.m[k], st, ind.deeper())
			if st.trailing || i < x.Len()-1 {
				o.add(punct(","))
			}
		}
		if x.Len() > 0 {
			o.add(leaf(kNewline, st.newline), leaf(kSpace, ind.current))
		}
		o.add(punct("}"))
	}
}

func (n *node) insertProp(at *int, name string, v any, st style, ind indents) *node {
	p := &node{kind: kProp}
	n.insert(at, p)
	p.add(leaf(kString, escape(name)), punct(":"), leaf(kSpace, " "))
	p.insertValue(nil, v, st, ind)
	return p
}

func (n *node) setPropValue(v any) {
	old := n.propValue()
	at, styled := len(n.kids), n
	if old != nil {
		at, styled = old.index(), old
	}
	ind := computeIndents(n)
	st := style{newlineKind(n.root()), usesTrailingCommas(styled)}
	if old != nil {
		old.removeRaw()
	}
	n.insertValue(&at, v, st, ind)
}

func (n *node) setRootValue(v any) {
	st := style{newlineKind(n), usesTrailingCommas(n)}
	ind := computeIndents(n)
	var at int
	if old := n.value(); old != nil {
		at = old.index()
		old.removeRaw()
	} else {
		at = len(n.kids)
		if at > 0 && n.kids[at-1].kind == kNewline {
			at--
		}
		if at > 0 && n.kids[at-1].kind == kComment {
			n.insert(&at, leaf(kNewline, st.newline))
		}
		if at >= len(n.kids) {
			n.insert(&at, leaf(kNewline, st.newline))
			at--
		}
	}
	n.insertValue(&at, v, st, ind)
}

// removeProp drops a property with its comma, indentation and line.
func removeProp(n *node) {
	parent, comma := n.parent, n.trailingComma()
	toNextLine := true
	if comma != nil {
		toNextLine = false
		for _, s := range comma.after() {
			if s.kind == kNewline {
				toNextLine = true
				break
			}
			if s.kind != kSpace && s.kind != kComment {
				break
			}
		}
	}
	for _, s := range n.before() {
		if !s.trivia() || s.kind == kNewline {
			break
		}
		s.removeRaw()
	}
	newline := false
	if comma != nil {
		for _, s := range slices.Clone(n.after()) {
			newline = newline || s.kind == kNewline
			last := s.is(",")
			s.removeRaw()
			if last {
				break
			}
		}
	} else {
		for _, s := range n.before() {
			if s.is(",") {
				s.removeRaw()
				break
			}
		}
	}
	if toNextLine && !newline {
		rest := slices.Clone(n.after())
		for i, s := range rest {
			if !s.trivia() {
				break
			}
			if s.kind == kNewline {
				s.removeRaw()
				break
			}
			if s.kind == kSpace && i+1 < len(rest) && !rest[i+1].trivia() {
				break
			}
			s.removeRaw()
		}
	}
	n.removeRaw()
	if len(parent.kids) >= 2 && !slices.ContainsFunc(parent.kids[1:len(parent.kids)-1], func(c *node) bool {
		return c.kind != kSpace && c.kind != kNewline
	}) {
		for _, c := range slices.Clone(parent.kids) {
			if c.kind == kSpace || c.kind == kNewline {
				c.removeRaw()
			}
		}
	}
}

// dropBlankLines removes blank lines at the start of seq and returns how many
// nodes it consumed.
func dropBlankLines(seq []*node) int {
	i := 0
	for ; ; i++ {
		if i == len(seq) {
			return i
		}
		if seq[i].kind == kNewline {
			i++
			break
		}
		if seq[i].kind != kSpace {
			return i + 1
		}
	}
	var pending []*node
	for ; i < len(seq); i++ {
		switch seq[i].kind {
		case kSpace:
			pending = append(pending, seq[i])
		case kNewline:
			seq[i].removeRaw()
			for _, s := range pending {
				s.removeRaw()
			}
			pending = nil
		default:
			return i + 1
		}
	}
	return i
}

func (n *node) ensureMultiline() {
	if slices.ContainsFunc(n.kids, func(k *node) bool { return k.kind == kNewline }) {
		return
	}
	ind, newline := computeIndents(n), newlineKind(n.root())
	inner := slices.Clone(n.kids[1 : len(n.kids)-1])
	at := 1
	for i := 0; i < len(inner); i++ {
		if inner[i].kind == kSpace {
			inner[i].removeRaw()
			continue
		}
		n.insert(&at, leaf(kNewline, newline), leaf(kSpace, ind.deeper().current))
		at++
		var spaces []*node
		for i+1 < len(inner) {
			i++
			if inner[i].kind == kSpace {
				spaces = append(spaces, inner[i])
				continue
			}
			at += 1 + len(spaces)
			spaces = nil
			if inner[i].is(",") {
				break
			}
		}
		for _, s := range spaces {
			s.removeRaw()
		}
	}
	n.insert(&at, leaf(kNewline, newline))
	if ind.current != "" {
		n.insert(&at, leaf(kSpace, ind.current))
	}
}

// appendProp adds a property after the last one of an object.
func (n *node) appendProp(name string, v any, keepBlank bool) {
	n.ensureMultiline()
	props := n.elements()
	if len(n.kids) >= 2 && !keepBlank {
		inner := slices.Clone(n.kids[1 : len(n.kids)-1])
		rest := inner[dropBlankLines(inner):]
		slices.Reverse(rest)
		dropBlankLines(rest)
	}
	st := style{newlineKind(n.root()), usesTrailingCommas(n)}
	ind := computeIndents(n)
	child := ind.deeper()
	if len(props) > 0 {
		child = computeIndents(props[0])
	}
	var at int
	if len(props) > 0 {
		previous := props[len(props)-1]
		if previous.trailingComma() == nil {
			i := previous.index() + 1
			n.insert(&i, punct(","))
		}
		comma := previous.trailingComma()
		at = comma.index() + 1
		for _, s := range comma.after() {
			if s.kind == kNewline {
				break
			}
			if s.kind != kComment && s.kind != kSpace {
				at = comma.index() + 1
				break
			}
			if s.kind == kComment {
				at = s.index() + 1
			}
		}
		n.insert(&at, leaf(kNewline, st.newline), leaf(kSpace, child.current))
		n.insertProp(&at, name, v, st, child)
	} else {
		at = n.kids[len(n.kids)-1].index()
		for i := len(n.kids) - 2; i >= 0; i-- {
			if k := n.kids[i].kind; k != kSpace && k != kNewline {
				break
			}
			at = i
		}
		n.insert(&at, leaf(kNewline, st.newline), leaf(kSpace, child.current))
		p := n.insertProp(&at, name, v, st, child)
		separated := false
		for _, s := range p.after() {
			if !s.trivia() {
				break
			}
			separated = separated || s.kind == kNewline
		}
		if !separated {
			n.insert(&at, leaf(kNewline, st.newline), leaf(kSpace, ind.current))
		}
	}
	if st.trailing {
		n.insert(&at, punct(","))
	}
}

func patchObject(n *node, desired *Object, keepBlank bool) {
	for _, p := range n.elements() {
		if _, ok := desired.Get(p.name()); !ok {
			removeProp(p)
		}
	}
	for _, name := range desired.keys {
		v := desired.m[name]
		p := n.property(name)
		if p == nil {
			n.appendProp(name, v, keepBlank)
			continue
		}
		if o, ok := v.(*Object); ok {
			if old := p.propValue(); old != nil && old.kind == kObject {
				patchObject(old, o, keepBlank)
				continue
			}
		}
		if old := p.propValue(); old == nil || !Equal(old.toValue(), v) {
			p.setPropValue(v)
		}
	}
}

// removeCommentsAbove drops the comment lines that touch the line of n from
// above.
func removeCommentsAbove(n *node) {
	for {
		kids := n.parent.kids
		end := n.index()
		for end > 0 && kids[end-1].kind == kSpace {
			end--
		}
		// kids[end-1] is the line break before n; the line above it must hold
		// nothing but comments.
		start, comment := end-1, false
		for start > 0 && (kids[start-1].kind == kSpace || kids[start-1].kind == kComment) {
			start--
			comment = comment || kids[start].kind == kComment
		}
		if !comment || kids[end-1].kind != kNewline || start == 0 || kids[start-1].kind != kNewline {
			return
		}
		for _, k := range slices.Clone(kids[start:end]) {
			k.removeRaw()
		}
	}
}

// Patch makes the root object of content equal to value, leaving untouched
// members as they were written.
func Patch(content string, value *Object) (string, error) { return patch(content, value, false, nil) }

// Edit is Patch that also keeps blank lines, which jsonc-parser drops around a
// member it adds. A member removed from the object at path, if one is given,
// takes the comment lines right above it along.
func Edit(content string, value *Object, path ...string) (string, error) {
	return patch(content, value, true, path)
}

func patch(content string, value *Object, keepBlank bool, path []string) (string, error) {
	isNew := strings.TrimSpace(content) == ""
	if _, err := Parse(content); err != nil {
		return "", fmt.Errorf("JSONC parse error: %w", err)
	}
	root, err := parseTree(content)
	if err != nil {
		return "", fmt.Errorf("JSONC parse error: %w", err)
	}
	object := root.value()
	if object == nil || object.kind != kObject {
		if object != nil || !isNew {
			return "", errors.New("expected JSON object")
		}
		root.setRootValue(NewObject())
		object = root.value()
	}
	if at, want := object, value; len(path) > 0 {
		for _, key := range path {
			p := at.property(key)
			o, _ := want.Get(key)
			next, ok := o.(*Object)
			if p == nil || !ok || p.propValue() == nil || p.propValue().kind != kObject {
				at = nil
				break
			}
			at, want = p.propValue(), next
		}
		if at != nil {
			for _, p := range at.elements() {
				if _, ok := want.Get(p.name()); !ok {
					removeCommentsAbove(p)
				}
			}
		}
	}
	patchObject(object, value, keepBlank)
	var b strings.Builder
	root.write(&b)
	out := b.String()
	if isNew && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out, nil
}

// RenameCommented renames a member of the object at path in place. It is false
// for a file without comments too: nothing is lost there when Patch moves the
// member to the end, as the Rust build does.
func RenameCommented(content string, path []string, from, to string) (string, bool) {
	root, err := parseTree(content)
	if err != nil {
		return "", false
	}
	at := root.value()
	for _, key := range path {
		if at == nil || at.kind != kObject {
			return "", false
		}
		p := at.property(key)
		if p == nil {
			return "", false
		}
		at = p.propValue()
	}
	if at == nil || at.kind != kObject || !root.commented() || at.property(from) == nil || at.property(to) != nil {
		return "", false
	}
	at.property(from).kids[0].text = escape(to)
	var b strings.Builder
	root.write(&b)
	return b.String(), true
}

func (n *node) commented() bool {
	return n.kind == kComment || slices.ContainsFunc(n.kids, (*node).commented)
}
