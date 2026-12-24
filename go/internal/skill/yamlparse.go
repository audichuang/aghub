package skill

// The parser half of the libyaml port: tokens to events.

type yamlEventKind int

const (
	evScalar yamlEventKind = iota
	evAlias
	evSequenceStart
	evSequenceEnd
	evMappingStart
	evMappingEnd
	evDocumentEnd
	evStreamEnd
)

type yamlEvent struct {
	kind   yamlEventKind
	mark   yamlMark
	anchor string // of the node, or what an alias names
	tagged bool
	tag    string
	value  string
	plain  bool
	target int // of an alias: the index of the anchored event
}

type yamlParser struct {
	yamlScanner
	state  func(*yamlParser) yamlEvent
	states []func(*yamlParser) yamlEvent
	marks  []yamlMark
}

// next returns the next event. The document start is not reported.
func (p *yamlParser) next() yamlEvent { return p.state(p) }

func (p *yamlParser) pushState(s func(*yamlParser) yamlEvent) { p.states = append(p.states, s) }

func (p *yamlParser) popState() {
	p.state = p.states[len(p.states)-1]
	p.states = p.states[:len(p.states)-1]
}

func (p *yamlParser) popMark() yamlMark {
	m := p.marks[len(p.marks)-1]
	p.marks = p.marks[:len(p.marks)-1]
	return m
}

func (p *yamlParser) wrong(context string, contextMark yamlMark, problem string, mark yamlMark) {
	panic(&yamlError{problem: problem, mark: mark, context: context, contextMark: contextMark})
}

func emptyScalar(mark yamlMark) yamlEvent { return yamlEvent{kind: evScalar, mark: mark, plain: true} }

func (p *yamlParser) documentStart() yamlEvent {
	switch t := p.peek(); t.kind {
	case tokStreamEnd:
		return yamlEvent{kind: evStreamEnd, mark: t.start}
	case tokVersionDirective, tokTagDirective, tokDocumentStart:
		p.directives()
		if t := p.peek(); t.kind != tokDocumentStart {
			p.wrong("", yamlMark{}, "did not find expected <document start>", t.start)
		}
		p.drop()
		p.pushState((*yamlParser).documentEnd)
		switch t := p.peek(); t.kind {
		case tokVersionDirective, tokTagDirective, tokDocumentStart, tokDocumentEnd, tokStreamEnd:
			p.popState()
			return emptyScalar(t.start)
		}
	default:
		p.pushState((*yamlParser).documentEnd)
	}
	return p.node(true, false)
}

func (p *yamlParser) documentEnd() yamlEvent {
	t := p.peek()
	if t.kind == tokDocumentEnd {
		p.drop()
	}
	return yamlEvent{kind: evDocumentEnd, mark: t.start}
}

// directives checks the directives before a "---". Their effect is ignored:
// frontmatter is cut at "---", so no document ever follows one.
func (p *yamlParser) directives() {
	version := false
	handles := map[string]bool{}
	for {
		t := p.peek()
		switch t.kind {
		case tokVersionDirective:
			if version {
				p.wrong("", yamlMark{}, "found duplicate %YAML directive", t.start)
			}
			if t.major != 1 || t.minor != 1 && t.minor != 2 {
				p.wrong("", yamlMark{}, "found incompatible YAML document", t.start)
			}
			version = true
		case tokTagDirective:
			if handles[t.value] {
				p.wrong("", yamlMark{}, "found duplicate %TAG directive", t.start)
			}
			handles[t.value] = true
		default:
			return
		}
		p.drop()
	}
}

func (p *yamlParser) blockNode() yamlEvent { return p.node(true, false) }

func (p *yamlParser) node(block, indentless bool) yamlEvent {
	t := p.peek()
	ev := yamlEvent{mark: t.start}
	if t.kind == tokAlias {
		p.popState()
		p.drop()
		ev.kind, ev.anchor = evAlias, t.value
		return ev
	}
	var tag yamlToken
	for t.kind == tokAnchor && ev.anchor == "" || t.kind == tokTag && !ev.tagged {
		if t.kind == tokAnchor {
			ev.anchor = t.value
		} else {
			ev.tagged, tag = true, t
		}
		p.drop()
		t = p.peek()
	}
	if ev.tagged {
		prefix, ok := map[string]string{"": "", "!": "!", "!!": "tag:yaml.org,2002:"}[tag.value]
		if !ok {
			p.wrong("while parsing a node", ev.mark, "found undefined tag handle", tag.start)
		}
		ev.tag = prefix + tag.suffix
	}
	start := func(kind yamlEventKind, state func(*yamlParser) yamlEvent) yamlEvent {
		ev.kind, p.state = kind, state
		return ev
	}
	switch {
	case indentless && t.kind == tokBlockEntry:
		return start(evSequenceStart, (*yamlParser).indentlessEntry)
	case t.kind == tokScalar:
		p.popState()
		p.drop()
		ev.value, ev.plain = t.value, t.plain
		return ev
	case t.kind == tokFlowSequenceStart:
		return start(evSequenceStart, (*yamlParser).flowSequenceFirst)
	case t.kind == tokFlowMappingStart:
		return start(evMappingStart, (*yamlParser).flowMappingFirst)
	case block && t.kind == tokBlockSequenceStart:
		return start(evSequenceStart, (*yamlParser).blockSequenceFirst)
	case block && t.kind == tokBlockMappingStart:
		return start(evMappingStart, (*yamlParser).blockMappingFirst)
	case ev.anchor != "" || ev.tagged:
		p.popState()
		ev.plain = true
		return ev
	}
	context := "while parsing a flow node"
	if block {
		context = "while parsing a block node"
	}
	p.wrong(context, ev.mark, "did not find expected node content", t.start)
	return ev
}

// child parses a node and then goes on with state, or yields an empty scalar at
// mark when the next token is one of stop.
func (p *yamlParser) child(state func(*yamlParser) yamlEvent, block, indentless bool, mark yamlMark, stop ...yamlTokenKind) yamlEvent {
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
func (p *yamlParser) open() {
	p.marks = append(p.marks, p.peek().start)
	p.drop()
}

// closeWith consumes the token that ends a collection.
func (p *yamlParser) closeWith(kind yamlEventKind) yamlEvent {
	mark := p.peek().start
	p.popState()
	p.popMark()
	p.drop()
	return yamlEvent{kind: kind, mark: mark}
}

func (p *yamlParser) blockSequenceFirst() yamlEvent {
	p.open()
	return p.blockSequenceEntry()
}

func (p *yamlParser) blockSequenceEntry() yamlEvent {
	t := p.peek()
	switch t.kind {
	case tokBlockEntry:
		p.drop()
		return p.child((*yamlParser).blockSequenceEntry, true, false, t.end, tokBlockEntry, tokBlockEnd)
	case tokBlockEnd:
		return p.closeWith(evSequenceEnd)
	}
	p.wrong("while parsing a block collection", p.popMark(), "did not find expected '-' indicator", t.start)
	return yamlEvent{}
}

func (p *yamlParser) indentlessEntry() yamlEvent {
	t := p.peek()
	if t.kind != tokBlockEntry {
		p.popState()
		return yamlEvent{kind: evSequenceEnd, mark: t.start}
	}
	p.drop()
	return p.child((*yamlParser).indentlessEntry, true, false, t.end, tokBlockEntry, tokKey, tokValue, tokBlockEnd)
}

func (p *yamlParser) blockMappingFirst() yamlEvent {
	p.open()
	return p.blockMappingKey()
}

func (p *yamlParser) blockMappingKey() yamlEvent {
	t := p.peek()
	switch t.kind {
	case tokKey:
		p.drop()
		return p.child((*yamlParser).blockMappingValue, true, true, t.end, tokKey, tokValue, tokBlockEnd)
	case tokBlockEnd:
		return p.closeWith(evMappingEnd)
	}
	p.wrong("while parsing a block mapping", p.popMark(), "did not find expected key", t.start)
	return yamlEvent{}
}

func (p *yamlParser) blockMappingValue() yamlEvent {
	t := p.peek()
	if t.kind != tokValue {
		p.state = (*yamlParser).blockMappingKey
		return emptyScalar(t.start)
	}
	p.drop()
	return p.child((*yamlParser).blockMappingKey, true, true, t.end, tokKey, tokValue, tokBlockEnd)
}

func (p *yamlParser) flowSequenceFirst() yamlEvent {
	p.open()
	return p.flowSequenceItem()
}

// flowComma consumes the "," between two entries.
func (p *yamlParser) flowComma(end yamlTokenKind, context, problem string) {
	switch t := p.peek(); t.kind {
	case end:
	case tokFlowEntry:
		p.drop()
	default:
		p.wrong(context, p.popMark(), problem, t.start)
	}
}

func (p *yamlParser) flowSequenceEntry() yamlEvent {
	p.flowComma(tokFlowSequenceEnd, "while parsing a flow sequence", "did not find expected ',' or ']'")
	return p.flowSequenceItem()
}

func (p *yamlParser) flowSequenceItem() yamlEvent {
	switch t := p.peek(); t.kind {
	case tokFlowSequenceEnd:
		return p.closeWith(evSequenceEnd)
	case tokKey:
		p.state = (*yamlParser).flowPairKey
		p.drop()
		return yamlEvent{kind: evMappingStart, mark: t.start}
	}
	p.pushState((*yamlParser).flowSequenceEntry)
	return p.node(false, false)
}

func (p *yamlParser) flowPairKey() yamlEvent {
	switch t := p.peek(); t.kind {
	case tokValue, tokFlowEntry, tokFlowSequenceEnd:
		// libyaml consumes the token here, whatever it is.
		p.drop()
		p.state = (*yamlParser).flowPairValue
		return emptyScalar(t.end)
	}
	p.pushState((*yamlParser).flowPairValue)
	return p.node(false, false)
}

func (p *yamlParser) flowPairValue() yamlEvent {
	t := p.peek()
	if t.kind == tokValue {
		p.drop()
		if t = p.peek(); t.kind != tokFlowEntry && t.kind != tokFlowSequenceEnd {
			p.pushState((*yamlParser).flowPairEnd)
			return p.node(false, false)
		}
	}
	p.state = (*yamlParser).flowPairEnd
	return emptyScalar(t.start)
}

func (p *yamlParser) flowPairEnd() yamlEvent {
	p.state = (*yamlParser).flowSequenceEntry
	return yamlEvent{kind: evMappingEnd, mark: p.peek().start}
}

func (p *yamlParser) flowMappingFirst() yamlEvent {
	p.open()
	return p.flowMappingItem()
}

func (p *yamlParser) flowMappingKey() yamlEvent {
	p.flowComma(tokFlowMappingEnd, "while parsing a flow mapping", "did not find expected ',' or '}'")
	return p.flowMappingItem()
}

func (p *yamlParser) flowMappingItem() yamlEvent {
	switch p.peek().kind {
	case tokFlowMappingEnd:
		return p.closeWith(evMappingEnd)
	case tokKey:
		p.drop()
		return p.child((*yamlParser).flowMappingValue, false, false, p.peek().start, tokValue, tokFlowEntry, tokFlowMappingEnd)
	}
	p.pushState((*yamlParser).flowMappingEmptyValue)
	return p.node(false, false)
}

func (p *yamlParser) flowMappingEmptyValue() yamlEvent {
	p.state = (*yamlParser).flowMappingKey
	return emptyScalar(p.peek().start)
}

func (p *yamlParser) flowMappingValue() yamlEvent {
	if p.peek().kind != tokValue {
		return p.flowMappingEmptyValue()
	}
	p.drop()
	return p.child((*yamlParser).flowMappingKey, false, false, p.peek().start, tokFlowEntry, tokFlowMappingEnd)
}

// loadYAML reads the first document as events. err is what ended it early; the
// events before it are still valid. more reports that anything follows.
func loadYAML(text string) (events []yamlEvent, err error, more bool) {
	p := &yamlParser{yamlScanner: newYAMLScanner(text), state: (*yamlParser).documentStart}
	defer func() {
		if r := recover(); r != nil {
			syntax, ok := r.(*yamlError)
			if !ok {
				panic(r)
			}
			err = syntax
		}
	}()
	anchors := map[string]int{}
	for {
		ev := p.next()
		switch ev.kind {
		case evStreamEnd:
			return events, nil, false
		case evDocumentEnd:
			return events, nil, p.followed()
		case evAlias:
			target, ok := anchors[ev.anchor]
			if !ok {
				return events, &yamlError{problem: "unknown anchor", mark: ev.mark}, false
			}
			ev.target = target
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
func (p *yamlParser) followed() (more bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*yamlError); !ok {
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
