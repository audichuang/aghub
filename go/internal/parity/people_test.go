package parity

import (
	"encoding/json"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The one deliberate difference in what is printed, and only on Windows: a path
// in text for people is C:\…, or ~\… for a skill, where Rust prints what it was
// joined from (~/.claude/skills, C:\Users\x\.claude/skills, \\?\C:\…). forPeople
// rewrites the oracle's text to that form. A --json field that is a real path
// stays as it is, and so do files; everything else must still be equal.

// printed is normalize for what a run printed or a route answered.
func (s *sandbox) printed(out string) string {
	if s.oracle && runtime.GOOS == "windows" {
		out = forPeople(out, s.Home)
	}
	return s.normalize(out)
}

var (
	stringLiteral = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"(\\s*:)?")
	// A verbatim, drive or share path, its separators single or as quoted text
	// doubles them.
	windowsPath = regexp.MustCompile("(?:\\\\{2,4}\\?\\\\{1,2}|\\b[A-Za-z]:[\\\\/]|\\\\{2,4}[\\w.$-]+\\\\)[^\\s'\"\x60,()│]*")
	shownSkill  = regexp.MustCompile("~/[^'\"\x60\\n]*?SKILL\\.md")
	canonical   = regexp.MustCompile("(?m)^(canonical_path:?\\s+)(\\S.*)$")
)

func forPeople(out, home string) string {
	if json.Valid([]byte(out)) {
		return jsonForPeople(out, home)
	}
	lines := strings.SplitAfter(out, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "{") && json.Valid([]byte(line)) {
			lines[i] = jsonForPeople(line, home)
		} else {
			lines[i] = textForPeople(line, home)
		}
	}
	return strings.Join(lines, "")
}

func textForPeople(text, home string) string {
	text = canonical.ReplaceAllStringFunc(text, func(line string) string {
		m := canonical.FindStringSubmatch(line)
		return m[1] + shownPath(m[2], home)
	})
	text = shownSkill.ReplaceAllStringFunc(text, backslashes)
	return windowsPath.ReplaceAllStringFunc(text, func(path string) string {
		if strings.HasPrefix(path, "\\\\\\\\") || strings.Contains(path, ":\\\\") { // quoted, as {:?} writes it
			return strings.ReplaceAll(nativePath(strings.ReplaceAll(path, "\\\\", "\\")), "\\", "\\\\")
		}
		return nativePath(path)
	})
}

func backslashes(path string) string { return strings.ReplaceAll(path, "/", "\\") }

func nativePath(path string) string {
	if share, ok := strings.CutPrefix(path, "\\\\?\\UNC\\"); ok {
		path = "\\\\" + share
	}
	return backslashes(strings.TrimPrefix(path, "\\\\?\\"))
}

// shownPath is a skill's location: Rust shortens a home path, except the \\?\
// one it gets by following a link.
func shownPath(path, home string) string {
	native := nativePath(path)
	if native != path && strings.HasPrefix(path, "\\\\?\\") {
		if rest, ok := strings.CutPrefix(native, home+"\\"); ok {
			return "~\\" + rest
		}
	}
	return native
}

// jsonForPeople rewrites the strings of a JSON text and nothing between them.
func jsonForPeople(text, home string) string {
	key := ""
	return stringLiteral.ReplaceAllStringFunc(text, func(literal string) string {
		if strings.HasSuffix(literal, ":") {
			key = literal[1:strings.LastIndexByte(literal, '"')]
			return literal
		}
		var value string
		if json.Unmarshal([]byte(literal), &value) != nil {
			return literal
		}
		people := value
		switch key {
		case "source_path", "canonical_path":
			if strings.HasSuffix(value, "SKILL.md") { // a sub-agent's is a real path
				people = shownPath(value, home)
			}
		case "global_read", "global_write", "project_read", "project_write", "folder_path":
			people = nativePath(value)
		case "error", "message", "reason", "fix", "detail", "warning":
			people = textForPeople(value, home)
		default:
			if windowsPath.FindStringIndex(value) == nil || windowsPath.FindStringIndex(value)[0] > 0 {
				people = textForPeople(value, home)
			}
		}
		if people == value {
			return literal
		}
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		_ = e.Encode(people)
		return strings.TrimSuffix(b.String(), "\n")
	})
}

func TestForPeople(t *testing.T) {
	const home = "C:\\Users\\al"
	for in, want := range map[string]string{
		"at C:\\Users\\al\\.claude/skills\\x, see ~/x": "at C:\\Users\\al\\.claude\\skills\\x, see ~/x",
		"in \"\\\\\\\\?\\\\D:\\\\p\\\\.a/b\"":          "in \"D:\\\\p\\\\.a\\\\b\"",
		"https://h/a/b and -a/-b":                      "https://h/a/b and -a/-b",
		"source_path     ~/.claude/skills/a\\SKILL.md\ncanonical_path  \\\\?\\C:\\Users\\al\\.aghub\\a\\SKILL.md": "source_path     ~\\.claude\\skills\\a\\SKILL.md\ncanonical_path  ~\\.aghub\\a\\SKILL.md",
		"canonical_path  \\\\?\\C:\\Users\\alice\\SKILL.md":                                                       "canonical_path  C:\\Users\\alice\\SKILL.md",
		"{\"source_path\": \"~/.claude/skills\\\\a\\\\SKILL.md\"}":                                                "{\"source_path\": \"~\\\\.claude\\\\skills\\\\a\\\\SKILL.md\"}",
		"{\"source_path\": \"C:\\\\x\\\\.claude/agents\\\\a.md\"}":                                                "{\"source_path\": \"C:\\\\x\\\\.claude/agents\\\\a.md\"}",
		"{\"paths\": [\"\\\\\\\\?\\\\C:\\\\x/y\"], \"error\": \"no C:\\\\x/y\"}":                                  "{\"paths\": [\"\\\\\\\\?\\\\C:\\\\x/y\"], \"error\": \"no C:\\\\x\\\\y\"}",
	} {
		if got := forPeople(in, home); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}
