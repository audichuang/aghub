package inference

// The Rust build sets no mode on Windows.
func chmodPrivate(string) error { return nil }
