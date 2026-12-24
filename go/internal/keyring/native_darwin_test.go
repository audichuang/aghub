package keyring_test

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/keyring"
)

func disallowPrompts(t *testing.T) {
	t.Helper()
	if err := keyring.DisallowPrompts(); err != nil {
		t.Fatal(err)
	}
}

// sameLayout is TestNativeSharedWithRustMacOS's job.
func sameLayout(*testing.T, string, string) {}

func security(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("/usr/bin/security", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("security %s: %v: %s", args[0], err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}

// partition is the keychain partition id of a binary's signature.
func partition(t *testing.T, binary string) string {
	t.Helper()
	out, err := exec.Command("/usr/bin/codesign", "-dvvv", binary).CombinedOutput()
	if err != nil {
		t.Fatalf("codesign %s: %v: %s", binary, err, out)
	}
	if team := regexp.MustCompile(`(?m)^TeamIdentifier=([A-Z0-9]+)$`).FindSubmatch(out); team != nil {
		return "teamid:" + string(team[1])
	}
	hash := regexp.MustCompile(`(?m)^CDHash=([0-9a-f]+)$`).FindSubmatch(out)
	if hash == nil {
		t.Fatalf("no CDHash for %s: %s", binary, out)
	}
	return "cdhash:" + string(hash[1])
}

// One program reading another's item normally asks the user, so the shared item
// is created open to all programs ("security -A") and both builds then write and
// read it. What the builds create themselves is compared by its attributes,
// which needs no access to the secret.
func TestNativeSharedWithRustMacOS(t *testing.T) {
	native(t)
	keychain, password := os.Getenv("AGHUB_TEST_KEYCHAIN"), os.Getenv("AGHUB_TEST_KEYCHAIN_PASSWORD")
	if keychain == "" {
		t.Fatal("AGHUB_TEST_KEYCHAIN is not set")
	}
	oracle := rust(t)
	keys := &inference.NativeCredentials{}
	account := func(id string) string { return "provider:" + id + ":api_key" }

	// Created items: the same class and attributes.
	rustID := oracle.add("fromrust", "sk-rust")
	goID := "go-created"
	oracle.cleanup(goID)
	if err := keys.SetAPIKey(goID, "sk-go"); err != nil {
		t.Fatal(err)
	}
	attributes := func(id string) string {
		out := security(t, "find-generic-password", "-s", service, "-a", account(id), keychain)
		out = regexp.MustCompile(`(?m)^.*"[cm]dat".*\n?`).ReplaceAllString(out, "")
		return strings.ReplaceAll(out, id, "<id>")
	}
	if want, got := attributes(rustID), attributes(goID); got != want {
		t.Errorf("item attributes differ\n--- oracle\n%s\n--- go\n%s", want, got)
	}

	// A shared item: a provider row without a key, then an item open to both.
	store := inference.Store{Dir: oracle.dataDir, Credentials: inference.FileCredentials{Path: t.TempDir() + "/keys.json"}}
	p, err := store.Create(inference.Input{LatinName: "shared", DisplayName: "s", Format: inference.Anthropic, APIBaseURL: "u", APIKey: "placeholder"})
	if err != nil {
		t.Fatal(err)
	}
	oracle.cleanup(p.ID)
	security(t, "add-generic-password", "-A", "-s", service, "-a", account(p.ID), "-w", "seed", keychain)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	partitions := strings.Join([]string{"apple-tool:", "apple:", "unsigned:", partition(t, self), partition(t, os.Getenv("AGHUB_ORACLE"))}, ",")
	security(t, "set-generic-password-partition-list", "-S", partitions, "-s", service, "-a", account(p.ID), "-k", password, keychain)

	oracle.run(nil, "inference", "update", p.ID, "--api-key", "sk-written-by-rust")
	if got, found, err := keys.APIKey(p.ID); err != nil || got != "sk-written-by-rust" {
		t.Fatalf("Go read %q found=%v %v", got, found, err)
	}
	if err := keys.SetAPIKey(p.ID, "sk-written-by-go"); err != nil {
		t.Fatal(err)
	}
	if got := security(t, "find-generic-password", "-w", "-s", service, "-a", account(p.ID), keychain); got != "sk-written-by-go" {
		t.Fatalf("the item holds %q", got)
	}
	if got := oracle.run(nil, "inference", "key", p.ID); !strings.Contains(got, "stored=true") {
		t.Fatalf("the oracle does not read Go's key: %s", got)
	}
	oracle.oracleKeeps(p.ID, "sk-written-by-go", func() string {
		return security(t, "find-generic-password", "-w", "-s", service, "-a", account(p.ID), keychain)
	})
	sameTrace(t, oracle, p.ID)
}
