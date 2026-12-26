package stub

// InferenceFixture is a recording of the page, for a scene or a test that
// answers a request with a changed copy of it.
func InferenceFixture(name string) string {
	b, err := fixtures.ReadFile("fixtures/inference/" + name + ".json")
	if err != nil {
		panic(err)
	}
	return string(b)
}
