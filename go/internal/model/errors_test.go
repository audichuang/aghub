package model

import (
	"encoding/json"
	"testing"
)

// serde writes Some(vec![]) and leaves None out.
func TestEmptyReadersAreWritten(t *testing.T) {
	for want, target := range map[string]RejectedTarget{
		`{"agent":"a","reason":"r"}`:              {Agent: "a", Reason: "r"},
		`{"agent":"a","reason":"r","readers":[]}`: {Agent: "a", Reason: "r", Readers: []RejectedTargetReader{}},
	} {
		if got, _ := json.Marshal(target); string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
