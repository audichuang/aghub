package inference

// SetReveal replaces what shows a file in the file manager, and returns what
// puts it back.
func SetReveal(f func(string) error) func() {
	old := reveal
	reveal = f
	return func() { reveal = old }
}

var LatinSuggestion = latinSuggestion
