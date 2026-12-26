package plugins

import (
	"context"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

// Every way a download can fail while the refs are listed, and whether it is
// reason enough to make a marketplace a copy, which is never undone. Only what
// shows the network breaking git's pack is.
func TestThroughSwitchesOnlyOnABrokenPack(t *testing.T) {
	const rpc = "error: RPC failed; "
	for name, tc := range map[string]struct {
		git      string
		ref      string
		switches bool
	}{
		"403 on the pack":           {git: rpc + "HTTP 403 curl 22 The requested URL returned error: 403\nfatal: expected 'packfile'", switches: true},
		"403, older git":            {git: rpc + "result=22, HTTP code = 403\nfatal: The remote end hung up unexpectedly", switches: true},
		"407 on the pack":           {git: rpc + "HTTP 407 curl 22 The requested URL returned error: 407", switches: true},
		"cut in the pack":           {git: rpc + "curl 18 transfer closed with outstanding read data remaining\nfatal: early EOF", switches: true},
		"reset, with the 200 named": {git: rpc + "HTTP 200 curl 56 Recv failure: Connection reset by peer", switches: true},
		"cut, older git":            {git: rpc + "result=18, HTTP code = 200\nfatal: early EOF", switches: true},
		"stall":                     {git: rpc + "curl 28 Operation too slow. Less than 1000 bytes/sec transferred the last 15 seconds", switches: true},
		"500 at GitHub":             {git: rpc + "HTTP 500 curl 22 The requested URL returned error: 500"},
		"503 at GitHub":             {git: rpc + "HTTP 503 curl 22 The requested URL returned error: 503"},
		"502, older git":            {git: rpc + "result=22, HTTP code = 502"},
		"429, rate limited":         {git: rpc + "HTTP 429 curl 22 The requested URL returned error: 429"},
		"401":                       {git: rpc + "HTTP 401 curl 22 The requested URL returned error: 401"},
		"refused object":            {git: "error: object 1111: missingEmail: invalid author/committer line - missing email\nfatal: fsck error in packed object\nfatal: index-pack failed"},
		"refused object, pipe gone": {git: rpc + "curl 23 Failed writing body\nfatal: fsck error in packed object"},
		"full disk":                 {git: rpc + "curl 23 Failed writing body\nfatal: write error: No space left on device"},
		"old git":                   {git: "error: unknown option `no-tags'\nusage: git clone"},
		"no words of the transport": {git: "fatal: early EOF\nfatal: index-pack failed"},
		"no such repository":        {git: "fatal: repository 'https://github.com/acme/market.git/' not found"},
		"no access":                 {git: "fatal: could not read Username for 'https://github.com': terminal prompts disabled"},
		"no such ref":               {git: "no pack", ref: "nope"},
		"too slow":                  {git: "pack sleeps"},
		"something git never said":  {git: "fatal: something else"},
		"gets through":              {git: "ok"},
	} {
		t.Run(name, func(t *testing.T) {
			mode := tc.git
			if mode != "no pack" && mode != "pack sleeps" && mode != "ok" {
				mode = "pack:" + mode
			}
			newBlockedWorld(t, mode)
			defer func(d time.Duration) { git.DownloadTimeout = d }(git.DownloadTimeout)
			if tc.git == "pack sleeps" {
				git.DownloadTimeout = time.Second
			}
			if err := through(context.Background(), repo{"acme/market", tc.ref}); (err != nil) != tc.switches {
				t.Errorf("switches %v: %v", err != nil, err)
			}
		})
	}
}
