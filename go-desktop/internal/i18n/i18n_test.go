package i18n

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"testing"
)

func TestLookup(t *testing.T) {
	zh := Load("zh_TW.UTF-8")
	if got := zh.T("updateAllSkills", "count", 3); got != "3 個技能可更新" {
		t.Errorf("T = %q", got)
	}
	// Missing at the top level: the React app shows the key too.
	if got := zh.T("discoverSkills"); got != "discoverSkills" {
		t.Errorf("T = %q", got)
	}
	for tag, want := range map[string]string{"zh-Hans-CN": "zh-Hans", "zh-CN": "zh-Hans", "zh-Hant": "zh-Hant", "zh-HK": "zh-Hant", "ja": "en", "": "en"} {
		if got := Language(tag); got != want {
			t.Errorf("Language(%q) = %q, want %q", tag, got, want)
		}
	}
}

// The embedded tables are the React app's, regenerated after any change of them.
func TestTablesAreCurrent(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	out := t.TempDir()
	cmd := exec.Command("node", "gen/gen.mjs", "../crates/desktop", out)
	cmd.Dir = "../.."
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		if !reflect.DeepEqual(parse(t, out+"/locales/"+lang+".json"), parse(t, "../assets/locales/"+lang+".json")) {
			t.Errorf("%s is stale: run node gen/gen.mjs ../crates/desktop", lang)
		}
	}
}

func parse(t *testing.T, path string) (v any) {
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	if err != nil {
		t.Fatal(err)
	}
	return v
}
