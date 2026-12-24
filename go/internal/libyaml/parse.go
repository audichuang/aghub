package libyaml

// The parser half of the libyaml port: tokens to events.

// EventKind is what an Event reports.
type EventKind int

// The kinds of event. Load reports neither of the last two.
const (
	Scalar EventKind = iota
	Alias
	SequenceStart
	SequenceEnd
	MappingStart
	MappingEnd
	DocumentEnd
	StreamEnd
)

// Event is one step of a document: a scalar, an alias, or an edge of a collection.
type Event struct {
	Kind   EventKind
	Mark   Mark
	anchor string // of the node, or what an alias names
	Tagged bool
	Tag    string
	Value  string
	Plain  bool
	Target int // of an alias: the index of the anchored event
}

type parser struct {
	scanner
	state  func(*parser) Event
	states []func(*parser) Event
	marks  []Mark
}

// next returns the next event. The document start is not reported.
func (p *parser) next() Event { return p.state(p) }

func (p *parser) pushState(s func(*parser) Event) { p.states = append(p.states, s) }

func (p *parser) popState() {
	p.state = p.states[len(p.states)-1]
	p.states = p.states[:len(p.states)-1]
}

func (p *parser) popMark() Mark {
	m := p.marks[len(p.marks)-1]
	p.marks = p.marks[:len(p.marks)-1]
	return m
}

func (p *parser) wrong(context string, contextMark Mark, problem string, mark Mark) {
	panic(&syntaxError{problem: problem, mark: mark, context: context, contextMark: contextMark})
}

func emptyScalar(mark Mark) Event { return Event{Kind: Scalar, Mark: mark, Plain: true} }

func (p *parser) documentStart() Event {
	switch t := p.peek(); t.kind {
	case tokStreamEnd:
		return Event{Kind: StreamEnd, Mark: t.start}
	case tokVersionDirective, tokTagDirective, tokDocumentStart:
		p.directives()
		if t := p.peek(); t.kind != tokDocumentStart {
			p.wrong("", Mark{}, "did not find expected <document start>", t.start)
		}
		p.drop()
		p.pushState((*parser).documentEnd)
		switch t := p.peek(); t.kind {
		case tokVersionDirective, tokTagDirective, tokDocumentStart, tokDocumentEnd, tokStreamEnd:
			p.popState()
			return emptyScalar(t.start)
		}
	default:
		p.pushState((*parser).documentEnd)
	}
	return p.node(true, false)
}

func (p *parser) documentEnd() Event {
	t := p.peek()
	if t.kind == tokDocumentEnd {
		p.drop()
	}
	return Event{Kind: DocumentEnd, Mark: t.start}
}

// directives checks the directives before a "---". Their effect is ignored:
// frontmatter is cut at "---", so no document ever follows one.
func (p *parser) directives() {
	version := false
	handles := map[string]bool{}
	for {
		t := p.peek()
		switch t.kind {
		case tokVersionDirective:
			if version {
				p.wrong("", Mark{}, "found duplicate %YAML directive", t.start)
			}
			if t.major != 1 || t.minor != 1 && t.minor != 2 {
				p.wrong("", Mark{}, "found incompatible YAML document", t.start)
			}
			version = true
		case tokTagDirective:
			if handles[t.value] {
				p.wrong("", Mark{}, "found duplicate %TAG directive", t.start)
			}
			handles[t.value] = true
		default:
			return
		}
		p.drop()
	}
}

func (p *parser) blockNode() Event { return p.node(true, false) }

func (p *parser) node(block, indentless bool) Event {
	t := p.peek()
	ev := Event{Mark: t.start}
	if t.kind == tokAlias {
		p.popState()
		p.drop()
		ev.Kind, ev.anchor = Alias, t.value
		return ev
	}
	var tag token
	for t.kind == tokAnchor && ev.anchor == "" || t.kind == tokTag && !ev.Tagged {
		if t.kind == tokAnchor {
			ev.anchor = t.value
		} else {
			ev.Tagged, tag = true, t
		}
		p.drop()
		t = p.peek()
	}
	if ev.Tagged {
		prefix, ok := map[string]string{"": "", "!": "!", "!!": "tag:yaml.org,2002:"}[tag.value]
		if !ok {
			p.wrong("while parsing a node", ev.Mark, "found undefined tag handle", tag.start)
		}
		ev.Tag = prefix + tag.suffix
	}
	start := func(kind EventKind, state func(*parser) Event) Event {
		ev.Kind, p.state = kind, state
		return ev
	}
	switch {
	case indentless && t.kind == tokBlockEntry:
		return start(SequenceStart, (*parser).indentlessEntry)
	case t.kind == tokScalar:
		p.popState()
		p.drop()
		ev.Value, ev.Plain = t.value, t.plain
		return ev
	case t.kind == tokFlowSequenceStart:
		return start(SequenceStart, (*parser).flowSequenceFirst)
	case t.kind == tokFlowMappingStart:
		return start(MappingStart, (*parser).flowMappingFirst)
	case block && t.kind == tokBlockSequenceStart:
		return start(SequenceStart, (*parser).blockSequenceFirst)
	case block && t.kind == tokBlockMappingStart:
		return start(MappingStart, (*parser).blockMappingFirst)
	case ev.anchor != "" || ev.Tagged:
		p.popState()
		ev.Plain = true
		return ev
	}
	context := "while parsing a flow node"
	if block {
		context = "while parsing a block node"
	}
	p.wrong(context, ev.Mark, "did not find expected node content", t.start)
	return ev
}

// child parses a node and then goes on with state, or yields an empty scalar at
// mark when the next token is one of stop.
func (p *parser) child(state func(*parser) Event, block, indentless bool, mark Mark, stop ...tokenKind) Event {
	kind := p.peek().kind
	for _, s := range stop {
		if kind == s {
			p.state = state
			return emptyScalar(mark)
		}
	}
	p.pushState(state)
	return p.node(block, indentless)
}

// open consumes the token that starts a collection.
func (p *parser) open() {
	p.marks = append(p.marks, p.peek().start)
	p.drop()
}

// closeWith consumes the token that ends a collection.
func (p *parser) closeWith(kind EventKind) Event {
	mark := p.peek().start
	p.popState()
	p.popMark()
	p.drop()
	return Event{Kind: kind, Mark: mark}
}

func (p *parser) blockSequenceFirst() Event {
	p.open()
	return p.blockSequenceEntry()
}

func (p *parser) blockSequenceEntry() Event {
	t := p.peek()
	switch t.kind {
	case tokBlockEntry:
		p.drop()
		return p.child((*parser).blockSequenceEntry, true, false, t.end, tokBlockEntry, tokBlockEnd)
	case tokBlockEnd:
		return p.closeWith(SequenceEnd)
	}
	p.wrong("while parsing a block collection", p.popMark(), "did not find expected '-' indicator", t.start)
	return Event{}
}

func (p *parser) indentlessEntry() Event {
	t := p.peek()
	if t.kind != tokBlockEntry {
		p.popState()
		return Event{Kind: SequenceEnd, Mark: t.start}
	}
	p.drop()
	return p.child((*parser).indentlessEntry, true, false, t.end, tokBlockEntry, tokKey, tokValue, tokBlockEnd)
}

func (p *parser) blockMappingFirst() Event {
	p.open()
	return p.blockMappingKey()
}

func (p *parser) blockMappingKey() Event {
	t := p.peek()
	switch t.kind {
	case tokKey:
		p.drop()
		return p.child((*parser).blockMappingValue, true, true, t.end, tokKey, tokValue, tokBlockEnd)
	case tokBlockEnd:
		return p.closeWith(MappingEnd)
	}
	p.wrong("while parsing a block mapping", p.popMark(), "did not find expected key", t.start)
	return Event{}
}

func (p *parser) blockMappingValue() Event {
	t := p.peek()
	if t.kind != tokValue {
		p.state = (*parser).blockMappingKey
		return emptyScalar(t.start)
	}
	p.drop()
	return p.child((*parser).blockMappingKey, true, true, t.end, tokKey, tokValue, tokBlockEnd)
}

func (p *parser) flowSequenceFirst() Event {
	p.open()
	return p.flowSequenceItem()
}

// flowComma consumes the "," between two entries.
func (p *parser) flowComma(end tokenKind, context, problem string) {
	switch t := p.peek(); t.kind {
	case end:
	case tokFlowEntry:
		p.drop()
	default:
		p.wrong(context, p.popMark(), problem, t.start)
	}
}

func (p *parser) flowSequenceEntry() Event {
	p.flowComma(tokFlowSequenceEnd, "while parsing a flow sequence", "did not find expected ',' or ']'")
	return p.flowSequenceItem()
}

func (p *parser) flowSequenceItem() Event {
	switch t := p.peek(); t.kind {
	case tokFlowSequenceEnd:
		return p.closeWith(SequenceEnd)
	case tokKey:
		p.state = (*parser).flowPairKey
		p.drop()
		return Event{Kind: MappingStart, Mark: t.start}
	}
	p.pushState((*parser).flowSequenceEntry)
	return p.node(false, false)
}

func (p *parser) flowPairKey() Event {
	switch t := p.peek(); t.kind {
	case tokValue, tokFlowEntry, tokFlowSequenceEnd:
		// libyaml consumes the token here, whatever it is.
		p.drop()
		p.state = (*parser).flowPairValue
		return emptyScalar(t.end)
	}
	p.pushState((*parser).flowPairValue)
	return p.node(false, false)
}

func (p *parser) flowPairValue() Event {
	t := p.peek()
	if t.kind == tokValue {
		p.drop()
		if t = p.peek(); t.kind != tokFlowEntry && t.kind != tokFlowSequenceEnd {
			p.pushState((*parser).flowPairEnd)
			return p.node(false, false)
		}
	}
	p.state = (*parser).flowPairEnd
	return emptyScalar(t.start)
}

func (p *parser) flowPairEnd() Event {
	p.state = (*parser).flowSequenceEntry
	return Event{Kind: MappingEnd, Mark: p.peek().start}
}

func (p *parser) flowMappingFirst() Event {
	p.open()
	return p.flowMappingItem()
}

func (p *parser) flowMappingKey() Event {
	p.flowComma(tokFlowMappingEnd, "while parsing a flow mapping", "did not find expected ',' or '}'")
	return p.flowMappingItem()
}

func (p *parser) flowMappingItem() Event {
	switch p.peek().kind {
	case tokFlowMappingEnd:
		return p.closeWith(MappingEnd)
	case tokKey:
		p.drop()
		return p.child((*parser).flowMappingValue, false, false, p.peek().start, tokValue, tokFlowEntry, tokFlowMappingEnd)
	}
	p.pushState((*parser).flowMappingEmptyValue)
	return p.node(false, false)
}

func (p *parser) flowMappingEmptyValue() Event {
	p.state = (*parser).flowMappingKey
	return emptyScalar(p.peek().start)
}

func (p *parser) flowMappingValue() Event {
	if p.peek().kind != tokValue {
		return p.flowMappingEmptyValue()
	}
	p.drop()
	return p.child((*parser).flowMappingKey, false, false, p.peek().start, tokFlowEntry, tokFlowMappingEnd)
}

// Load reads the first document as events. err is what ended it early; the
// events before it are still valid. more reports that anything follows.
func Load(text string) (events []Event, err error, more bool) {
	p := &parser{scanner: newScanner(text), state: (*parser).documentStart}
	defer func() {
		if r := recover(); r != nil {
			syntax, ok := r.(*syntaxError)
			if !ok {
				panic(r)
			}
			err = syntax
		}
	}()
	anchors := map[string]int{}
	for {
		ev := p.next()
		switch ev.Kind {
		case StreamEnd:
			return events, nil, false
		case DocumentEnd:
			return events, nil, p.followed()
		case Alias:
			target, ok := anchors[ev.anchor]
			if !ok {
				return events, &syntaxError{problem: "unknown anchor", mark: ev.Mark}, false
			}
			ev.Target = target
		default:
			if ev.anchor != "" {
				anchors[ev.anchor] = len(events)
			}
		}
		events = append(events, ev)
	}
}

// followed reports whether the stream goes on after a document, be it with
// something malformed.
func (p *parser) followed() (more bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*syntaxError); !ok {
				panic(r)
			}
			more = true
		}
	}()
	for p.peek().kind == tokDocumentEnd {
		p.drop()
	}
	return p.peek().kind != tokStreamEnd
}
