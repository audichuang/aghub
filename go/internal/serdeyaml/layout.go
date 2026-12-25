package serdeyaml

// Place is where a node of a document stands, for editing the text in place.
// Its Content is parallel to that of the Node Parse returns, except that an
// alias has none.
type Place struct {
	// Block is a collection in block style.
	Block bool
	// [Start, End) are byte offsets. A block collection ends with its last
	// entry, a block scalar after its last line break.
	Start, End int
	Content    []*Place
}

// Layout is the places of the first document, nil if it is empty or invalid.
func Layout(content string) *Place {
	events, _, _, err := parse(content)
	if err != nil || len(events) == 0 {
		return nil
	}
	i := 0
	var read func() *Place
	read = func() *Place {
		e := events[i]
		i++
		at := &Place{Start: e.mark.index, End: e.end}
		if e.kind != mappingStartEvent && e.kind != sequenceStartEvent {
			return at
		}
		at.Block = !e.flow
		for events[i].kind != mappingEndEvent && events[i].kind != sequenceEndEvent {
			child := read()
			at.Content = append(at.Content, child)
			at.End = max(at.End, child.End)
		}
		if e.flow {
			at.End = events[i].mark.index + 1
		}
		i++
		return at
	}
	return read()
}
