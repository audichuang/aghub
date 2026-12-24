//go:build windows && winfail

package winfail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/keyring"
)

const keyringService = "aghub.inference_provider"

// stored is the key in the Credential Manager, "" and false when there is none.
func stored(t *testing.T, id string) (string, bool) {
	ring, err := keyring.Open()
	check(err)
	defer ring.Close()
	key, err := ring.Get(keyringService, "provider:"+id+":api_key")
	if errors.Is(err, keyring.ErrNotFound) {
		return "", false
	}
	if err != nil {
		t.Errorf("reading the credential of %s: %v", id, err)
		return "", false
	}
	return key, true
}

func addKeyed(w *world, bin, name, key string) (result, string) {
	w.env["AGHUB_INFERENCE_API_KEY"] = key
	defer delete(w.env, "AGHUB_INFERENCE_API_KEY")
	res := w.run(bin, "inference add --latin-name "+name+" --display-name "+name+" --format anthropic --api-base-url https://x.example")
	if res.code != 0 {
		return res, ""
	}
	out, err := w.command(context.Background(), goBin, "inference list --json").Output()
	check(err)
	var list []struct {
		ID        string `json:"id"`
		LatinName string `json:"latin_name"`
	}
	check(json.Unmarshal(out, &list))
	for _, p := range list {
		if p.LatinName == name {
			return res, p.ID
		}
	}
	return res, ""
}

// rustReads proves the Rust build reads key exactly: an update whose row write
// fails puts back the key it read.
func rustReads(t *testing.T, w *world, id, key string) {
	db, err := sql.Open("sqlite", w.path("$D/"+inference.FileName))
	check(err)
	defer db.Close()
	_, err = db.Exec("CREATE TRIGGER boom BEFORE UPDATE ON inference_providers BEGIN SELECT RAISE(ABORT, 'boom'); END")
	check(err)
	defer db.Exec("DROP TRIGGER boom")
	res := w.run(oracleBin, "inference update "+id+" --api-key never-kept")
	if res.code == 0 || !strings.Contains(res.stderr, "boom") || strings.Contains(res.stderr, "rollback") {
		t.Errorf("oracle update: %s", res)
	}
	if got, _ := stored(t, id); got != key {
		t.Errorf("Rust restored %d bytes of the key, want %d", len(got), len(key))
	}
}

// TestCredentials: keys written by one build are read and deleted by the other.
func TestCredentials(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Fatal("writes to the Windows Credential Manager: CI only")
	}
	r := newReport(t, "Windows Credential Manager across builds")
	// The limit is 2560 bytes, 1280 UTF-16 units.
	keys := []struct{ name, key string }{
		{"ascii", "sk-0123456789abcdef"},
		{"chinese and emoji", "sk-金鑰-ключ-🚀-é"},
		{"quotes and spaces inside", `sk "a b" 'c' \ % ^ & |`},
		{"one character", "k"},
		{"600 characters", strings.Repeat("a", 600)},
		{"1280 units", strings.Repeat("a", 1280)},
		{"1280 units, chinese", strings.Repeat("鑰", 1280)},
		{"1280 units, surrogate pairs", strings.Repeat("🚀", 640)},
		{"1281 units", strings.Repeat("a", 1281)},
		{"over the limit by a surrogate pair", strings.Repeat("a", 1279) + "🚀"},
		{"8000 characters", strings.Repeat("a", 8000)},
	}
	for i, k := range keys {
		t.Run(k.name, func(t *testing.T) {
			r.t = t
			for _, dir := range []struct {
				writer, other string
				from, to      string
			}{{goBin, oracleBin, "Go", "Rust"}, {oracleBin, goBin, "Rust", "Go"}} {
				r.cases++
				where := k.name + " | written by " + dir.from + ", deleted by " + dir.to
				name := "p" + string(rune('a'+i))
				// The other build refuses or takes the same keys.
				v := newWorld(t)
				reference, refID := addKeyed(v, dir.other, name, k.key)
				if refID != "" {
					v.run(dir.other, "inference delete --yes "+refID)
				}
				v.close()
				w := newWorld(t)
				added, id := addKeyed(w, dir.writer, name, k.key)
				if added != reference {
					r.fail(where, "the builds differ\nwriter %s\nother %s", added, reference)
				}
				if added.code != 0 {
					r.note("refused by both: "+k.name, clip(added.stderr))
					w.close()
					continue
				}
				if got, ok := stored(t, id); !ok || got != k.key {
					r.fail(where, "stored %d bytes (found %t), want %d", len(got), ok, len(k.key))
				}
				if dir.from == "Go" {
					rustReads(t, w, id, k.key)
				}
				if res := w.run(dir.other, "inference key "+id); !strings.Contains(res.stdout, "stored=true") {
					r.fail(where, "%s does not see the key: %s", dir.to, res)
				}
				// The other build replaces it in place, then the writer deletes
				// nothing: the other does.
				if res := w.run(dir.other, "inference update "+id+" --api-key replaced-金"); res.code != 0 {
					r.fail(where, "update by %s: %s", dir.to, res)
				}
				if got, _ := stored(t, id); got != "replaced-金" {
					r.fail(where, "after the update the key is %q", got)
				}
				if res := w.run(dir.other, "inference delete --yes "+id); res.code != 0 {
					r.fail(where, "delete by %s: %s", dir.to, res)
				}
				if got, ok := stored(t, id); ok {
					r.fail(where, "the credential is still there after the delete: %d bytes", len(got))
				}
				w.close()
			}
		})
	}
	r.t = t
}
