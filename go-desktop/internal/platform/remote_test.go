package platform

import (
	"encoding/json"
	"testing"

	"github.com/audichuang/aghub/go/server"
)

func TestForwarded(t *testing.T) {
	port := uint16(8443)
	for want, in := range map[string]server.ResolvedToken{
		`{"token":"T","origin":{"scheme":"https","host":"git.internal","port":8443}}`: {Token: "T", Scheme: "https", Host: "git.internal", Port: &port},
		`{"token":"T","origin":{"scheme":"ssh","host":"h","port":null}}`:              {Token: "T", Scheme: "ssh", Host: "h"},
		`{"token":"T","origin":null}`:                                                 {Token: "T"},
	} {
		if got, err := json.Marshal(forwarded(in)); string(got) != want || err != nil {
			t.Errorf("%s, %v; want %s", got, err, want)
		}
	}
}
