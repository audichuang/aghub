package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/keyring"
)

// The routes that need a key, which no release build of Rust can be run against
// without the machine's keyring. The statuses and bodies are routes/inference.rs.

// expect runs one request and checks the status and that the body holds every
// part of want.
func expect(t *testing.T, s *server, method, path, body string, status int, want ...string) string {
	t.Helper()
	code, got := call(s, method, path, body)
	if code != status {
		t.Fatalf("%s %s: %d %s, want %d", method, path, code, got, status)
	}
	for _, part := range want {
		if !strings.Contains(got, part) {
			t.Errorf("%s %s: %s\nlacks %s", method, path, got, part)
		}
	}
	return got
}

// idIn is the first "id" of a body.
func idIn(body string) string {
	_, rest, _ := strings.Cut(body, `"id":"`)
	id, _, _ := strings.Cut(rest, `"`)
	return id
}

const newProvider = `{"latin_name":"acme","display_name":"Acme","format":"openai_responses",` +
	`"api_base_url":"https://a.example/v1","api_key":"sk-first-123456789","models":["m1","m2"]}`

func homeFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), path))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestProviderKeyLifecycle(t *testing.T) {
	ring := &fakeRing{entries: map[string]string{}}
	s, log := testServer(t, ring)

	answer := expect(t, s, "POST", "/inference/providers", newProvider, http.StatusCreated, `"masked_api_key":"sk-`)
	if strings.Contains(answer, "sk-first-123456789") {
		t.Fatal("the answer carries the key: ", answer)
	}
	id := idIn(answer)
	expect(t, s, "GET", "/inference/providers/acme/password", "", 200, `{"latin_name":"acme","api_key":"sk-first-123456789"}`)
	expect(t, s, "PUT", "/inference/providers/acme", `{"api_key":"sk-second-987654321"}`, 200)
	expect(t, s, "GET", "/inference/providers/acme/password", "", 200, "sk-second-987654321")

	agent := `{"inference_provider_id":"` + id + `"}`
	matched := `"matched_inference_provider":{"id":"` + id + `","latin_name":"acme","display_name":"Acme","model_count":2}`

	// Claude: bound and active, rekeyed, re-synced to the new first model.
	binding := idIn(expect(t, s, "POST", "/inference/agents/claude/providers", agent, http.StatusCreated, matched))
	claude := "/inference/agents/claude/providers/" + binding
	expect(t, s, "GET", "/inference/agents/claude/state", "", 200, `"active_provider_id":"`+binding+`"`, matched)
	expect(t, s, "PUT", claude, `{"api_key":"sk-third-111111111"}`, 200, `"active_provider_id":"`+binding+`"`)
	if got := homeFile(t, ".claude/settings.json"); !strings.Contains(got, "sk-third-111111111") || !strings.Contains(got, `"m1"`) {
		t.Fatal("settings.json after rekey: ", got)
	}
	expect(t, s, "PUT", "/inference/providers/acme", `{"models":["m9"]}`, 200)
	matched = strings.Replace(matched, `"model_count":2`, `"model_count":1`, 1)
	expect(t, s, "POST", claude+"/sync", "", 200, matched)
	if got := homeFile(t, ".claude/settings.json"); !strings.Contains(got, `"m9"`) {
		t.Fatal("settings.json after sync: ", got)
	}

	// Codex and OpenCode: written, listed as matched, re-synced.
	codex := idIn(expect(t, s, "POST", "/inference/agents/codex/providers", agent, http.StatusCreated, matched))
	expect(t, s, "GET", "/inference/agents/codex/providers", "", 200, matched)
	expect(t, s, "GET", "/inference/agents/codex/state", "", 200, `"selected_provider_id":"`+codex+`"`, matched)
	expect(t, s, "POST", "/inference/agents/codex/providers/"+codex+"/sync", "", 200, matched)
	openCode := idIn(expect(t, s, "POST", "/inference/agents/opencode/providers", agent, http.StatusCreated, `"matched_inference_provider":null`))
	expect(t, s, "GET", "/inference/agents/opencode/providers", "", 200, matched)
	expect(t, s, "POST", "/inference/agents/opencode/providers/"+openCode+"/sync", "", 200, matched)

	if got := homeFile(t, "opencode/opencode.json"); got == "" {
		t.Fatal("no OpenCode config was written")
	}

	// A provider whose key is gone.
	saved := ring.entries["provider:"+id+":api_key"]
	delete(ring.entries, "provider:"+id+":api_key")
	missing := "inference provider 'Acme' has no stored API key"
	expect(t, s, "POST", "/inference/agents/claude/providers", agent, 422, `"code":"MISSING_CREDENTIAL"`, missing)
	expect(t, s, "GET", "/inference/providers/acme/password", "", 404, `"code":"RESOURCE_NOT_FOUND"`, missing)
	ring.entries["provider:"+id+":api_key"] = saved

	// An unreachable keyring leaves every file and row as it was.
	before := homeFile(t, ".claude/settings.json") + homeFile(t, ".codex/config.toml") + homeFile(t, "opencode/opencode.json")
	ring.fail = &keyring.Error{Unavailable: true}
	expect(t, s, "DELETE", "/inference/providers/acme", "", 503, `"code":"KEYCHAIN_UNAVAILABLE"`)
	ring.fail = nil
	after := homeFile(t, ".claude/settings.json") + homeFile(t, ".codex/config.toml") + homeFile(t, "opencode/opencode.json")
	if before != after {
		t.Fatal("a refused delete changed an agent file")
	}
	expect(t, s, "GET", "/inference/providers", "", 200, id)

	expect(t, s, "DELETE", "/inference/providers/acme", "", http.StatusNoContent)
	expect(t, s, "GET", "/inference/providers", "", 200, "[]")
	if len(ring.entries) != 0 {
		t.Error("keys left in the keyring: ", len(ring.entries))
	}
	left := homeFile(t, ".claude/settings.json") + homeFile(t, ".codex/config.toml") +
		homeFile(t, "opencode/opencode.json") + homeFile(t, "opencode/auth.json")
	for _, key := range []string{"sk-first", "sk-second", "sk-third"} {
		if strings.Contains(left, key) {
			t.Error("a deleted provider's key is still in an agent file: ", key)
		}
		if strings.Contains(log.String(), key) {
			t.Error("a key is in the log: ", log.String())
		}
	}
}

// Rust drops the inline keys of the other OpenCode providers when it deletes
// one; issue #116 keeps them.
func TestDeleteOpenCodeKeepsOtherKeys(t *testing.T) {
	s, _ := testServer(t, nil)
	path := filepath.Join(os.Getenv("HOME"), "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	config := `{"provider":{"a":{"options":{"apiKey":"sk-keep-me"}},"b":{"options":{}}}}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	expect(t, s, "DELETE", "/inference/agents/opencode/providers/b", "", http.StatusNoContent)
	if got := homeFile(t, "opencode/opencode.json"); !strings.Contains(got, "sk-keep-me") {
		t.Fatal("the other provider's key is gone: ", got)
	}
}

// The vendored list is what presetsFrom makes of the catalog the Rust build
// ships, so a new catalog there fails here until it is regenerated:
// UPDATE_PRESETS=1 go test ./internal/api -run Vendored
func TestVendoredPresets(t *testing.T) {
	catalog, err := os.Open("../../../crates/api/src/dto/data/models_dev_api.json")
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	presets, err := presetsFrom(catalog)
	if err != nil {
		t.Fatal(err)
	}
	want, err := encode(presets)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("UPDATE_PRESETS") != "" {
		var out bytes.Buffer
		zip, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
		zip.Write(want)
		zip.Close()
		if err := os.WriteFile("data/presets.json.gz", out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	unzip, err := gzip.NewReader(bytes.NewReader(vendoredPresets))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(unzip)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("data/presets.json.gz is stale (%d bytes, want %d): %v", len(got), len(want), err)
	}
}

func TestFetchedPresets(t *testing.T) {
	answer, status := "", http.StatusOK
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer fake.Close()
	old := presetsURL
	presetsURL = fake.URL
	defer func() { presetsURL = old }()
	s, _ := testServer(t, nil)

	answer = `{"z":{"id":"openai","name":"openAI","npm":"@ai-sdk/openai","doc":"https://d","models":{"b":{},"a":{}}},` +
		`"a":{"id":"x","name":"Zed","npm":"@ai-sdk/openai-compatible","api":"https://x"},` +
		`"skipped":{"id":"y","name":"No address","npm":"@ai-sdk/openai-compatible"}}`
	expect(t, s, "GET", "/inference/presets", "", 200, `[{"id":"openai","name":"openAI","api_base_url":"https://api.openai.com/v1",`+
		`"format":"openai_responses","models":["a","b"],"logo":"openai","homepage":"https://d"},`+
		`{"id":"x","name":"Zed","api_base_url":"https://x","format":"openai_completions","models":[],"logo":"x"}]`)

	// Anything unusable is answered with the vendored list.
	for _, c := range []struct {
		answer string
		status int
	}{{"{}", 200}, {"nonsense", 200}, {answer, 500}} {
		answer, status = c.answer, c.status
		expect(t, s, "GET", "/inference/presets", "", 200, `{"id":"302ai",`)
	}
}
