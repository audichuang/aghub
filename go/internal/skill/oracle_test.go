package skill

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/profiletest"
)

// These compare against the released Rust binary; set AGHUB_ORACLE to run them.
func oracle(t *testing.T) func(args ...string) ([]byte, error) {
	bin := os.Getenv("AGHUB_ORACLE")
	if bin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("AGHUB_ORACLE is not set")
		}
		t.Skip("set AGHUB_ORACLE to the released aghub-cli")
	}
	home := t.TempDir()
	env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + home + "/config",
		"XDG_DATA_HOME=" + home + "/data", "XDG_STATE_HOME=" + home + "/state", "AGHUB_DATA_DIR=" + home + "/aghub"}
	if runtime.GOOS == "windows" {
		profiletest.Claim(t)
		env = append(env, "PATH="+filepath.Join(os.Getenv("SystemRoot"), "System32"))
		for _, key := range []string{"SystemRoot", "TEMP", "TMP"} {
			env = append(env, key+"="+os.Getenv(key))
		}
	} else {
		env = append(env, "PATH=/usr/bin:/bin")
	}
	t.Setenv("XDG_STATE_HOME", home+"/state")
	return func(args ...string) ([]byte, error) {
		cmd := exec.Command(bin, append([]string{"-g", "-a", "claude"}, args...)...)
		cmd.Env, cmd.Dir = env, home
		return cmd.CombinedOutput()
	}
}

// The folder hash depends on the collation order of every name at once, so a
// single divergence from the Rust collator anywhere changes the digest.
func TestOracleHash(t *testing.T) {
	run := oracle(t)
	ranges := [][2]rune{
		{' ', '~'}, {'a', 'z'}, {'A', 'Z'}, {0xA0, 0x24F}, {0x300, 0x36F}, {0x370, 0x3FF}, {0x400, 0x4FF},
		{0x591, 0x6FF}, {0x900, 0x9FF}, {0xE00, 0xEFF}, {0xF00, 0xFBC}, {0x1000, 0x109F}, {0x1100, 0x11FF},
		{0x1E00, 0x1FFF}, {0x2000, 0x2BFF}, {0x3000, 0x30FF}, {0x3400, 0x3500}, {0x4E00, 0x4F00}, {0xAC00, 0xAD00},
		{0xF900, 0xFAFF}, {0xFB00, 0xFFEE}, {0x1F300, 0x1F9FF}, {0x20000, 0x20100},
	}
	for round := range 6 {
		r := rand.New(rand.NewPCG(uint64(round), 7))
		name := "h" + string(rune('a'+round))
		source := filepath.Join(t.TempDir(), name)
		put(t, filepath.Join(source, "SKILL.md"), md(name))
		for made := 0; made < 2500; {
			var b strings.Builder
			// Few ranges per name, so names share prefixes and differ late.
			pick := ranges[r.IntN(len(ranges))]
			for range 1 + r.IntN(6) {
				if r.IntN(3) == 0 {
					pick = ranges[r.IntN(len(ranges))]
				}
				c := pick[0] + r.Int32N(pick[1]-pick[0]+1)
				if c != '/' {
					b.WriteRune(c)
				}
			}
			// NTFS reads ':' as a stream suffix, not a name: TestOracleHashOddName.
			if s := b.String(); s != "" && s != "." && s != ".." && len(s) < 200 && (runtime.GOOS != "windows" || !strings.Contains(s, ":")) {
				// The filesystem refuses some names; O_EXCL skips its aliases.
				if f, err := os.OpenFile(filepath.Join(source, s), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
					f.Write([]byte{byte(made)})
					f.Close()
				}
				made++
			}
		}
		if out, err := run("add", "skill", "--from", source); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var lockFile struct {
			Skills map[string]struct{ ContentHash string }
		}
		data, err := os.ReadFile(filepath.Join(os.Getenv("XDG_STATE_HOME"), "skills", ".skill-lock.json"))
		must(t, err)
		must(t, json.Unmarshal(data, &lockFile))
		files, err := CollectFiles(source)
		must(t, err)
		rust, got := lockFile.Skills[name].ContentHash, folderHash(t, source)
		t.Logf("round %d: %d files, rust %s go %s", round, len(files), rust, got)
		if rust != got {
			t.Errorf("round %d: hashes differ", round)
		}
	}
}

// On NTFS " :s" leaves a file named " ", which neither build can hash; elsewhere
// it is an ordinary name.
func TestOracleHashOddName(t *testing.T) {
	run := oracle(t)
	source := filepath.Join(t.TempDir(), "odd")
	put(t, filepath.Join(source, "SKILL.md"), md("odd"))
	put(t, filepath.Join(source, " :s"), "stream")
	out, rustErr := run("add", "skill", "--from", source)
	got, err := FolderHash(source)
	if runtime.GOOS == "windows" {
		if rustErr == nil {
			t.Fatalf("the oracle hashed it, so this compares nothing new: %s", out)
		}
		// What findable guards against: the name opens as the folder itself.
		again, listErr := os.ReadDir(source + `\ `)
		t.Logf("rust: %s; listing %q by handle: %v %v", out, source+`\ `, again, listErr)
	}
	if (rustErr != nil) != (err != nil) {
		t.Fatalf("rust %v %s; go %q %v", rustErr, out, got, err)
	}
	if err != nil {
		if !strings.Contains(string(out), err.Error()) {
			t.Errorf("rust %s; go %v", out, err)
		}
		return
	}
	var lockFile struct {
		Skills map[string]struct{ ContentHash string }
	}
	data, err := os.ReadFile(lock.GlobalPath())
	must(t, err)
	must(t, json.Unmarshal(data, &lockFile))
	if rust := lockFile.Skills["odd"].ContentHash; rust != got {
		t.Errorf("rust %s, go %s", rust, got)
	}
}

// Go must rewrite a lock the Rust binary wrote without changing a byte.
func TestOracleLockBytes(t *testing.T) {
	run := oracle(t)
	global := filepath.Join(os.Getenv("XDG_STATE_HOME"), "skills", ".skill-lock.json")
	// The released binary reads floats correctly rounded (serde_json's
	// float_roundtrip, on through feature unification), so strconv matches it.
	r := rand.New(rand.NewPCG(1, 2))
	floats := make([]string, 3000)
	for i := range floats {
		floats[i] = strconv.FormatUint(r.Uint64()>>r.IntN(64), 10)
		if floats[i] != "0" && r.IntN(2) == 0 {
			floats[i] += strconv.FormatUint(r.Uint64(), 10)
		}
		if r.IntN(3) != 0 {
			floats[i] += "." + strconv.FormatUint(r.Uint64()>>r.IntN(64), 10) + strings.Repeat("0", r.IntN(3))
		}
		if r.IntN(2) == 0 {
			floats[i] += "e" + strconv.Itoa(r.IntN(600)-330)
		}
		if v, err := strconv.ParseFloat(floats[i], 64); err != nil || math.Abs(v) > 1e300 {
			floats[i] = "-0"
		}
	}
	put(t, global, `{"floats":[`+strings.Join(floats, ",")+`],"version":3,"zeta":{"b":1,"a":[]},"alpha":[1.50,1e2,-0,18446744073709551615,18446744073709551616,1e30,1e-7,1.0e300,{},null,true,
1e15,1e16,1e17,1.5e16,123456789012345680.0,9007199254740993.0,1e-4,1e-5,1e-6,1.234e-5,0.00001234,100e-2,-1e16,-9223372036854775808,-9223372036854775809,5e-324,1.7976931348623157e308,3.14,1E5,12345678.9012345,
2.2250738585072011e-308,7.0517578125000000000000000001e-5,89255.0e-22,123456789012345678901234567890.5e-10,18446744073709551615.9,-0.0,1e-400,0e999999999999],
"text":"<&> \u0001\u007f\u2028é\t\/","skills":{"old":{"source":"s","sourceType":"git","sourceUrl":"u","skillFolderHash":"","installedAt":"i","updatedAt":"u","z":1,"a":{"y":1,"b":2}}},
"dismissed":{"findSkillsPrompt":true,"other":1},"lastSelectedAgents":["claude"]}`)
	source := filepath.Join(t.TempDir(), "bytes")
	put(t, filepath.Join(source, "SKILL.md"), md("bytes"))
	if out, err := run("add", "skill", "--from", source); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rust, err := os.ReadFile(global)
	must(t, err)
	if !strings.Contains(string(rust), `"bytes"`) || !strings.Contains(string(rust), `"zeta"`) {
		t.Fatalf("the oracle did not rewrite the seeded lock:\n%s", rust)
	}
	parsed, err := lock.ReadGlobalChecked()
	must(t, err)
	must(t, lock.WriteGlobal(parsed))
	got, err := os.ReadFile(global)
	must(t, err)
	if string(got) != string(rust) {
		t.Errorf("rust:\n%s\ngo:\n%s", rust, got)
	}
}

// The Rust binary must read a package Go wrote. Its `add --from <file>` then
// always fails hashing the file as a folder, so reaching that step is the proof;
// a package it cannot parse stops earlier with another message.
func TestOraclePackage(t *testing.T) {
	run := oracle(t)
	out := filepath.Join(t.TempDir(), "packed.skill")
	must(t, Pack(testSkillDir(t, "packed"), out))
	o, err := run("add", "skill", "--from", out)
	if err == nil || !strings.Contains(string(o), "Failed to hash skill") {
		t.Errorf("%v\n%s", err, o)
	}
}

func TestOracleFrontmatter(t *testing.T) {
	run := oracle(t)
	values := []string{
		"plain", "1.50", "7", "-0", "+12", "0x1F", "0o17", "0b11", "007", "1e3", "1.", ".5", "1_000", ".inf", "-.Inf", ".NaN",
		"inf", "nan", "true", "False", "yes", "off", "null", "~", "", "2026-01-02", "'quoted'", "\"dq \\u00e9\"", "[a, b]", "{k: v, n: 1}",
		"[]", "!!str 5", "!!int 5", "!custom x", "|\n  block\n  text", ">\n  folded\n  text", "a # comment", "&x anchored", "中文",
		"! ", "! foo", "! 5", "! 'q'", "! [a, ! b]", "! {a: 1}", "{! a: b}", "[! a: b]", "{a: ! }", "[&x ! y, *x]", "! &x z", "&x ! z",
		"&x ! {k: v}", "! &x [k]", "\n  ! k: v", "\n  &a ! k: v", "!\n  k: v", "!\n  ! k: v", "&a !\n  k: ! v", "&a # c\n  !\n  k: v",
		"&a\n  ! k: v", "!\n  - ! a\n  - !\n    - b", "&k\n  - ! a", "[!foo!bar x]", "[!a%20b x]", "[!<!v> x]", "[!<foo> x]", "[!é x]", "[!a.b/c x, !!str y]",
		"[!a#b x]", "[!!set {a}]", "\n  ? ! \n  : ! ", "{! : ! }", "!!null", "[!!foo x]", "[!<!!foo> x]", "!<!!bool> x", "&a !<!!int> x", "[!<!> x]",
		"18446744073709551616", "123456789012345678", "1e400", "0.1000000000000000055", "1e21",
	}
	for i, value := range values {
		for _, field := range []string{"name", "description", "version", "author"} {
			name := "f" + field[:1] + string(rune('a'+i/26)) + string(rune('a'+i%26))
			front := map[string]string{"name": name, "description": "a description", "version": "v", "author": "a"}
			front[field] = value
			content := "---\n"
			for _, key := range []string{"name", "description", "version", "author"} {
				content += key + ": " + front[key] + "\n"
			}
			content += "---\nbody\n"
			source := filepath.Join(t.TempDir(), name)
			put(t, filepath.Join(source, "SKILL.md"), content)
			out, err := run("--json", "add", "skill", "--from", source)
			parsed, goErr := ParseSkillMD(content)
			if (err != nil) != (goErr != nil) {
				// The CLI may refuse a parsed name for its own reasons.
				if goErr != nil || field != "name" {
					t.Errorf("%s: %q: rust %v %s; go %v", field, value, err, out, goErr)
				}
				continue
			}
			if goErr != nil {
				if !strings.Contains(string(out), goErr.Error()) && !strings.Contains(goErr.Error(), "Invalid YAML") {
					t.Errorf("%s: %q: rust %s; go %v", field, value, out, goErr)
				}
				continue
			}
			out, err = run("--json", "describe", "skills", parsed.Name)
			if err != nil {
				t.Logf("%s: %q: describe: %s", field, value, out)
				continue
			}
			var view struct {
				Name, Description string
				Version, Author   *string
			}
			must(t, json.Unmarshal(out, &view))
			text := func(s *string) string {
				if s == nil {
					return "<none>"
				}
				return *s
			}
			if view.Name != parsed.Name || view.Description != parsed.Description ||
				text(view.Version) != text(parsed.Version) || text(view.Author) != text(parsed.Author) {
				t.Errorf("%s: %q:\nrust %q %q %q %q\ngo   %q %q %q %q", field, value,
					view.Name, view.Description, text(view.Version), text(view.Author),
					parsed.Name, parsed.Description, text(parsed.Version), text(parsed.Author))
			}
		}
	}
}

// Broken and odd YAML gets the same verdict, message and version text.
func TestOracleYAML(t *testing.T) {
	run := oracle(t)
	seeds := []string{
		"x: [a, b]\ny: {c: d}\n", "x: 'a b'\ny: \"q\\n\"\n", "x: &a !t v\ny: *a\n", "x:\n  - a\n  - b: c\n    d: e\n",
		"x: |-\n  t\n  u\ny: >+\n  k\n", "? k\n: v\n# c\nz: 1 # d\n", "%YAML 1.1\nx: !!str a\n", "%TAG !e! tag:x,2:\nx: !e!foo a\n",
		"x: \"\\x41\\u00e9\\U0001F600 \\\n  b\\ty\n\n  c\"\n", "x: !<tag:y%C3%A9> v\ny: !a%20b [1, 2]\n",
		"x: |2-\n   t\n\n    u\n\n# c\ny: >\n  a\n  b\n\n   c\n  d\n", "x: [a: b, ? c : d, {e, f: }, ]\n", "- a\n-\n  - b\n- ? c\n",
		"x: a\u0085y: b\u2028z: c\r\nw: d\re: 中文\n", "x: plain\n  more\n\n  text # c\ny:\n- a\n- b\n", "x: &a {k: [*a]}\n",
		"...\n", "x: 1.5\ny: 0x1F\nz: ~\n", "x: !!int 5\ny: !!float 1\nz: !!bool true\n",
		"- &x 1\n- &x 2\n- &y {k: *x}\n- *x\n- *y\n", "? &x a\n: &x b\n? *x\n: &y {k: {l: 1, l: 2}}\n", "{0.0: 1, -0.0: 2}\n", "{.nan: 1, 1: 2, 1.0: 3, .NaN: 4}\n",
		"? !a b\n: 1\n? {a: 1, b: 2}\n: 2\n? {b: 2, a: 1}\n: 3\n", "[! a, !<!!b> c, !<!!> d, ! [e], !f {? !g h : i}]\n",
	}
	const alphabet = "[]{}:,-?!&*#|>'\"%@`\t\n \\ab1.~"
	r := rand.New(rand.NewPCG(5, 6))
	// Input is decoded in steps, so a control character beats an earlier error only within one.
	long := []string{"x: @\n#" + strings.Repeat("y", 1000) + "\a", "x: @\n#" + strings.Repeat("y", 20000) + "\a", "x:\n" + strings.Repeat("é", 9000) + "\a"}
	dir := t.TempDir()
	described := 0
	for i := range 800 {
		name := "s" + strconv.Itoa(i)
		source := filepath.Join(dir, name)
		text := []byte(seeds[r.IntN(len(seeds))])
		if r.IntN(3) == 0 {
			text = append(text, seeds[r.IntN(len(seeds))]...)
		}
		for range 1 + r.IntN(3) {
			at, c := r.IntN(len(text)), alphabet[r.IntN(len(alphabet))]
			switch r.IntN(3) {
			case 0:
				text[at] = c
			case 1:
				text = slices.Insert(text, at, c)
			case 2:
				text = slices.Delete(text, at, at+1)
			}
		}
		if i < len(long) {
			text = []byte(long[i])
		}
		if !utf8.Valid(text) || strings.Contains(string(text), "---") {
			continue
		}
		content := "---\nname: " + name + "\ndescription: d\n" + string(text) + "\n---\n"
		if r.IntN(2) == 0 {
			content = "---\nname: " + name + "\ndescription: d\nversion:\n  " + strings.ReplaceAll(string(text), "\n", "\n  ") + "\n---\n"
		}
		put(t, filepath.Join(source, "SKILL.md"), content)
		out, _ := run("add", "skill", "--from", source)
		parsed, err := ParseSkillMD(content)
		if err != nil {
			// This build leaves the value out of the message: it may be a secret.
			if !strings.Contains(quotedValue.ReplaceAllString(string(out), "$1"), err.Error()) {
				t.Errorf("%q:\nrust %s\ngo   %v", content, out, err)
			}
			continue
		}
		if strings.Contains(string(out), "Failed to parse skill") {
			t.Errorf("%q: go accepts, rust: %s", content, out)
		}
		out, _ = run("--json", "describe", "skills", name)
		var view struct{ Version *string }
		if err := json.Unmarshal(out, &view); err != nil {
			t.Errorf("%q: %s", content, out)
		} else if (view.Version == nil) != (parsed.Version == nil) || view.Version != nil && *view.Version != *parsed.Version {
			t.Errorf("%q:\nrust %s\ngo   %v", content, out, parsed.Version)
		}
		described++
	}
	if described == 0 {
		t.Error("no case was accepted")
	}
}

var quotedValue = regexp.MustCompile(`(invalid (?:type|value): (?:string|integer|boolean|floating point))(?: "(?:[^"\\]|\\.)*"| ` + "`[^`]*`)")

// Rust's {:?} escapes by its own Unicode version. The error for a repeated key
// quotes it whole, so one call compares thousands of characters.
func TestOracleQuote(t *testing.T) {
	run := oracle(t)
	source := filepath.Join(t.TempDir(), "quote")
	for first := rune(0); first < 0x110000; first += 0x10000 {
		var chars strings.Builder
		for r := first; r < first+0x10000; r++ {
			// Skip most of the uniform Han, private-use and empty planes.
			if utf8.ValidRune(r) && (r < 0x3400 || r > 0xA000 && r < 0xAC10 || r > 0xD700 && r < 0x20000 || r%97 == 0) {
				fmt.Fprintf(&chars, `\U%08X`, r)
			}
		}
		content := "---\nname: quote\ndescription: d\n? \"" + chars.String() + "\"\n: 1\n? \"" + chars.String() + "\"\n: 2\n---\n"
		put(t, filepath.Join(source, "SKILL.md"), content)
		out, _ := run("add", "skill", "--from", source)
		_, err := ParseSkillMD(content)
		if err == nil || !strings.Contains(string(out), err.Error()) {
			t.Errorf("plane %X: rust and go quote differently", first>>16)
		} else if n := chars.Len() / 10; len(err.Error()) < n {
			t.Errorf("plane %X: %d characters, message %.200q", first>>16, n, err)
		}
	}
}

// A repeated skill key is refused or accepted, and rewritten, as Rust does.
func TestOracleRepeatedKeys(t *testing.T) {
	run := oracle(t)
	const entry = `{"source":"s","sourceType":"github","sourceUrl":"u","skillFolderHash":"","installedAt":"i","updatedAt":"u"}`
	source := filepath.Join(t.TempDir(), "bytes")
	put(t, filepath.Join(source, "SKILL.md"), md("bytes"))
	for _, first := range []string{"{}", "null", strings.Replace(entry, `"s"`, `"t"`, 1), strings.Replace(entry, "{", `{"ref":1,`, 1),
		strings.Replace(entry, "{", `{"source":"s",`, 1)} {
		raw := `{"version":3,"skills":{"a":` + first + `,"a":` + entry + `},"x":1,"x":2}`
		put(t, lock.GlobalPath(), raw)
		out, rustErr := run("add", "skill", "--from", source)
		rust, err := os.ReadFile(lock.GlobalPath())
		must(t, err)
		if (rustErr != nil) != (string(rust) == raw) {
			t.Fatalf("%s: %v\n%s", first, rustErr, out)
		}
		put(t, lock.GlobalPath(), raw)
		goErr := lock.ModifyGlobal(func(l *lock.GlobalFile) { l.Extra["touched"] = true })
		if (goErr != nil) != (rustErr != nil) {
			t.Errorf("%s: rust %v, go %v", first, rustErr, goErr)
		}
		if goErr == nil && !strings.Contains(string(rust), `"x": 2`) || goErr == nil && lock.ReadGlobal().Skills["a"].Source != "s" {
			t.Error("the last value of a repeated key wins")
		}
	}
	if err := os.Remove(lock.GlobalPath()); err != nil {
		t.Error(err)
	}
}
