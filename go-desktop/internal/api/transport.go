package api

import "encoding/json/v2"

// MarshalJSON writes exactly the members of the variant Type names: the flat
// struct cannot say that stdio sends "env": null while sse sends no env at all.
func (t TransportDto) MarshalJSON() ([]byte, error) {
	if t.Type == "stdio" {
		return json.Marshal(struct {
			Type    string             `json:"type"`
			Command string             `json:"command"`
			Args    []string           `json:"args"`
			Env     *map[string]string `json:"env"`
			Timeout *int64             `json:"timeout"`
		}{t.Type, t.Command, t.Args, t.Env, t.Timeout}, json.Deterministic(true))
	}
	return json.Marshal(struct {
		Type    string             `json:"type"`
		URL     string             `json:"url"`
		Headers *map[string]string `json:"headers"`
		Timeout *int64             `json:"timeout"`
	}{t.Type, t.URL, t.Headers, t.Timeout}, json.Deterministic(true))
}
