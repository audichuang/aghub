package keyring_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	gocli "github.com/audichuang/aghub/go/internal/cli"
	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/keyring"
	"github.com/audichuang/aghub/go/internal/paths"
)

// These tests write to the OS keyring. ci/native-keyring.sh runs them on
// throwaway runners; they must never run on a developer's machine.
func native(t *testing.T) {
	t.Helper()
	if os.Getenv("AGHUB_TEST_NATIVE_KEYRING") != "1" {
		t.Skip("set by ci/native-keyring.sh only")
	}
	if os.Getenv("CI") == "" {
		t.Fatal("refusing to touch a real keyring: CI is not set")
	}
	// The home stays the real one, for its keyring; the mutation lock goes here.
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	disallowPrompts(t)
}

const service = "aghub.inference_provider"

func TestNativeRoundTrip(t *testing.T) {
	native(t)
	ring, err := keyring.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ring.Close()
	user := "provider:go-roundtrip:api_key"
	if _, err := ring.Get(service, user); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("get of a missing item: %v", err)
	}
	for _, secret := range []string{"first", "second 金鑰 🚀"} {
		if err := ring.Set(service, user, secret); err != nil {
			t.Fatal(err)
		}
		if got, err := ring.Get(service, user); err != nil || got != secret {
			t.Fatalf("get = %q %v, want %q", got, err, secret)
		}
	}
	if err := ring.Delete(service, user); err != nil {
		t.Fatal(err)
	}
	if err := ring.Delete(service, user); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

// create stores a provider under a throwaway home, where its lock file goes. Only
// for this call: the macOS keychain is found through HOME.
func create(t *testing.T, store inference.Store, in inference.Input) inference.Provider {
	t.Helper()
	elsewhere := t.TempDir()
	defer func(on bool) { paths.FoldersFromEnv = on }(paths.FoldersFromEnv)
	paths.FoldersFromEnv = true
	for _, key := range []string{"HOME", "USERPROFILE"} {
		defer os.Setenv(key, os.Getenv(key))
		os.Setenv(key, elsewhere)
	}
	p, err := store.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type cli struct {
	t       *testing.T
	dataDir string
}

func rust(t *testing.T) cli {
	t.Helper()
	if os.Getenv("AGHUB_ORACLE") == "" {
		t.Fatal("AGHUB_ORACLE is not set")
	}
	return cli{t, t.TempDir()}
}

// run fails rather than hangs if a keyring prompt ever appears.
func (c cli) run(env []string, args ...string) string {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("AGHUB_ORACLE"), args...)
	cmd.Env = append(append(os.Environ(), "AGHUB_DATA_DIR="+c.dataDir), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		c.t.Fatalf("oracle %v: %v: %s", args, err, out)
	}
	return string(out)
}

// add has the oracle create a provider, and its keyring item.
func (c cli) add(name, key string) string {
	c.t.Helper()
	out := c.run([]string{"AGHUB_INFERENCE_API_KEY=" + key},
		"inference", "add", "--latin-name", name, "--display-name", name, "--format", "anthropic", "--api-base-url", "u", "--json")
	var provider inference.Provider
	if err := json.Unmarshal([]byte(out), &provider); err != nil {
		c.t.Fatal(err, out)
	}
	c.cleanup(provider.ID)
	return provider.ID
}

func (c cli) cleanup(id string) {
	c.t.Cleanup(func() { (&inference.NativeCredentials{}).DeleteAPIKey(id) })
}

// oracleKeeps proves the oracle reads key exactly. It never prints a key, but an
// update whose row write fails puts back the one it read.
func (c cli) oracleKeeps(id, key string, read func() string) {
	c.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(c.dataDir, inference.FileName))
	if err != nil {
		c.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TRIGGER boom BEFORE UPDATE ON inference_providers BEGIN SELECT RAISE(ABORT, 'boom'); END"); err != nil {
		c.t.Fatal(err)
	}
	defer db.Exec("DROP TRIGGER boom")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("AGHUB_ORACLE"), "inference", "update", id, "--api-key", "never-kept")
	cmd.Env = append(os.Environ(), "AGHUB_DATA_DIR="+c.dataDir)
	// A database error means the keyring read and write both went through.
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "boom") || strings.Contains(string(out), "rollback") {
		c.t.Fatalf("oracle update: %v: %s", err, out)
	}
	if got := read(); got != key {
		c.t.Fatalf("the oracle restored %q, want %q", got, key)
	}
}

// sameTrace compares what `-v inference key` logs in both builds, once each is
// allowed to read the item. zbus logs its own internals, which Go does not have.
func sameTrace(t *testing.T, oracle cli, id string) {
	t.Helper()
	variable := regexp.MustCompile(`elapsed=\S+ elapsed_secs=\S+|Instantiated at [0-9.]+`)
	ours := regexp.MustCompile(`credential store|entry|^# summary`)
	trace := func(out string) (lines []string) {
		for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
			if ours.MatchString(line) {
				lines = append(lines, variable.ReplaceAllString(line, "<...>"))
			} else if line != "" {
				t.Log("not compared: ", line)
			}
		}
		return lines
	}
	args := []string{"-v", "inference", "key", id}
	want := trace(oracle.run(nil, args...))
	t.Setenv("AGHUB_DATA_DIR", oracle.dataDir)
	var stdout, stderr bytes.Buffer
	if code := gocli.Run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	if got := trace(stderr.String()); !slices.Equal(got, want) {
		t.Errorf("-v differs\n--- oracle\n%s\n--- go\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// Both directions on Linux and Windows. macOS asks the user before one program
// reads another's item, so it has its own test.
func TestNativeSharedWithRust(t *testing.T) {
	native(t)
	if runtime.GOOS == "darwin" {
		t.Skip("see TestNativeSharedWithRustMacOS")
	}
	oracle := rust(t)
	keys := &inference.NativeCredentials{}
	read := func(id string) string {
		t.Helper()
		key, found, err := keys.APIKey(id)
		if err != nil || !found {
			t.Fatalf("read %s: found=%v %v", id, found, err)
		}
		return key
	}

	const secret = "sk-rust-金鑰-🚀-0123456789"
	id := oracle.add("fromrust", secret)
	if got := read(id); got != secret {
		t.Fatalf("Go read %q of the oracle's key", got)
	}

	store := inference.Store{Dir: oracle.dataDir, Credentials: keys}
	p := create(t, store, inference.Input{LatinName: "fromgo", DisplayName: "g", Format: inference.Anthropic, APIBaseURL: "u", APIKey: secret})
	oracle.cleanup(p.ID)
	if got := oracle.run(nil, "inference", "key", p.ID); !strings.Contains(got, "stored=true") {
		t.Fatalf("the oracle does not read Go's key: %s", got)
	}
	sameLayout(t, id, p.ID)
	oracle.oracleKeeps(p.ID, secret, func() string { return read(p.ID) })
	sameTrace(t, oracle, p.ID)

	// The oracle overwrites the item Go created, not a second one.
	oracle.run(nil, "inference", "update", p.ID, "--api-key", "replaced-by-rust")
	if got := read(p.ID); got != "replaced-by-rust" {
		t.Fatalf("after the oracle's update Go reads %q", got)
	}
	if err := keys.SetAPIKey(id, "replaced-by-go"); err != nil {
		t.Fatal(err)
	}
	oracle.run(nil, "inference", "update", id, "--api-key", "rust-again")
	if got := read(id); got != "rust-again" {
		t.Fatalf("Go reads %q", got)
	}
}
