package api

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

func init() {
	handle("GET /integrations/code-editors", codeEditors)
	handle("POST /integrations/open-with-editor", openWithEditor)
	handle("GET /integrations/preferences", preferences)
}

type editor struct {
	id, name, command                 string
	macApps, windowsPaths, linuxPaths []string
	flatpaks                          []string
}

var editors = []editor{
	{id: "vs_code", name: "VS Code", command: "code",
		macApps:      []string{"Visual Studio Code.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\Programs\Microsoft VS Code\Code.exe`, `%ProgramFiles%\Microsoft VS Code\Code.exe`},
		linuxPaths:   []string{"/usr/bin/code", "/usr/share/code/bin/code", "/snap/bin/code"},
		flatpaks:     []string{"com.visualstudio.code"}},
	{id: "vs_code_insiders", name: "VS Code Insiders", command: "code-insiders",
		macApps: []string{"Visual Studio Code - Insiders.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\Programs\Microsoft VS Code Insiders\Code - Insiders.exe`,
			`%ProgramFiles%\Microsoft VS Code Insiders\Code - Insiders.exe`},
		linuxPaths: []string{"/usr/bin/code-insiders", "/snap/bin/code-insiders"},
		flatpaks:   []string{"com.visualstudio.code.insiders"}},
	{id: "cursor", name: "Cursor", command: "cursor",
		macApps:      []string{"Cursor.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\Programs\cursor\Cursor.exe`, `%LOCALAPPDATA%\cursor\Cursor.exe`},
		linuxPaths:   []string{"/usr/bin/cursor", "/opt/Cursor/cursor"}},
	{id: "windsurf", name: "Windsurf", command: "windsurf",
		macApps:      []string{"Windsurf.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\Programs\Windsurf\Windsurf.exe`},
		linuxPaths:   []string{"/usr/bin/windsurf", "/opt/Windsurf/windsurf"}},
	{id: "zed", name: "Zed", command: "zed",
		macApps:      []string{"Zed.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\Zed\zed.exe`},
		linuxPaths:   []string{"/usr/bin/zed", "/usr/local/bin/zed"},
		flatpaks:     []string{"dev.zed.Zed"}},
	{id: "anti_gravity", name: "AntiGravity", command: "antigravity", macApps: []string{"Antigravity.app"}},
	{id: "trae", name: "Trae", command: "trae",
		macApps:      []string{"Trae.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\Programs\Trae\Trae.exe`},
		linuxPaths:   []string{"/usr/bin/trae"}},
	{id: "sublime_text", name: "Sublime Text", command: "subl",
		macApps:      []string{"Sublime Text.app"},
		windowsPaths: []string{`%ProgramFiles%\Sublime Text\subl.exe`, `%ProgramFiles%\Sublime Text 3\subl.exe`},
		linuxPaths:   []string{"/usr/bin/subl", "/opt/sublime_text/sublime_text", "/snap/bin/subl"},
		flatpaks:     []string{"com.sublimetext.three"}},
	{id: "web_storm", name: "WebStorm", command: "webstorm",
		macApps: []string{"WebStorm.app"},
		windowsPaths: []string{`%ProgramFiles%\JetBrains\WebStorm\bin\webstorm64.exe`,
			`%LOCALAPPDATA%\JetBrains\Toolbox\scripts\webstorm.cmd`},
		linuxPaths: []string{"/usr/bin/webstorm", "/usr/local/bin/webstorm", "/snap/bin/webstorm"},
		flatpaks:   []string{"com.jetbrains.WebStorm"}},
	{id: "intellij_idea", name: "IntelliJ IDEA", command: "idea",
		macApps: []string{"IntelliJ IDEA.app", "IntelliJ IDEA CE.app"},
		windowsPaths: []string{`%ProgramFiles%\JetBrains\IntelliJ IDEA\bin\idea64.exe`,
			`%ProgramFiles%\JetBrains\IntelliJ IDEA Community Edition\bin\idea64.exe`,
			`%LOCALAPPDATA%\JetBrains\Toolbox\scripts\idea.cmd`},
		linuxPaths: []string{"/usr/bin/idea", "/usr/local/bin/idea", "/snap/bin/intellij-idea-ultimate", "/snap/bin/intellij-idea-community"},
		flatpaks:   []string{"com.jetbrains.IntelliJ-IDEA-Ultimate", "com.jetbrains.IntelliJ-IDEA-Community"}},
	{id: "go_land", name: "GoLand", command: "goland",
		macApps: []string{"GoLand.app"},
		windowsPaths: []string{`%ProgramFiles%\JetBrains\GoLand\bin\goland64.exe`,
			`%LOCALAPPDATA%\JetBrains\Toolbox\scripts\goland.cmd`},
		linuxPaths: []string{"/usr/bin/goland", "/usr/local/bin/goland", "/snap/bin/goland"},
		flatpaks:   []string{"com.jetbrains.GoLand"}},
	{id: "rust_rover", name: "RustRover", command: "rustrover",
		macApps: []string{"RustRover.app"},
		windowsPaths: []string{`%ProgramFiles%\JetBrains\RustRover\bin\rustrover64.exe`,
			`%LOCALAPPDATA%\JetBrains\Toolbox\scripts\rustrover.cmd`},
		linuxPaths: []string{"/usr/bin/rustrover", "/usr/local/bin/rustrover", "/snap/bin/rustrover"},
		flatpaks:   []string{"com.jetbrains.RustRover"}},
	{id: "fleet", name: "Fleet", command: "fleet",
		macApps:      []string{"Fleet.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\JetBrains\Toolbox\scripts\fleet.cmd`},
		linuxPaths:   []string{"/usr/bin/fleet", "/usr/local/bin/fleet"}},
	{id: "nova", name: "Nova", command: "nova", macApps: []string{"Nova.app"}},
	{id: "vs_codium", name: "VSCodium", command: "codium",
		macApps:      []string{"VSCodium.app"},
		windowsPaths: []string{`%LOCALAPPDATA%\Programs\VSCodium\VSCodium.exe`, `%ProgramFiles%\VSCodium\VSCodium.exe`},
		linuxPaths:   []string{"/usr/bin/codium", "/snap/bin/codium"},
		flatpaks:     []string{"com.vscodium.codium"}},
}

// expandEnv replaces the %VAR% placeholders of the Windows install paths.
func expandEnv(template string, lookup func(string) (string, bool)) string {
	for _, name := range []string{"LOCALAPPDATA", "APPDATA", "ProgramFiles", "ProgramFiles(x86)", "USERPROFILE", "SystemDrive"} {
		if value, ok := lookup(name); ok {
			template = strings.ReplaceAll(template, "%"+name+"%", value)
		}
	}
	return template
}

// installed finds the editor where its installer puts it.
func (e editor) installed() (string, bool) {
	switch runtime.GOOS {
	case "darwin":
		home := paths.Home()
		for _, app := range e.macApps {
			dirs := []string{"/Applications"}
			if home != "" {
				dirs = append(dirs, paths.Join(home, "Applications"))
			}
			for _, dir := range dirs {
				if path := paths.Join(dir, app); paths.Exists(path) {
					return path, true
				}
			}
		}
	case "windows":
		for _, template := range e.windowsPaths {
			if path := expandEnv(template, os.LookupEnv); paths.Exists(path) {
				return path, true
			}
		}
	case "linux":
		for _, path := range e.linuxPaths {
			if paths.Exists(path) {
				return path, true
			}
		}
		for _, id := range e.flatpaks {
			if exec.Command("flatpak", "info", id).Run() == nil {
				return "flatpak::" + id, true
			}
		}
	}
	return "", false
}

// which is the command on PATH, spelled as the Rust `which` crate spells it.
func which(command string) (string, bool) {
	path, err := exec.LookPath(command)
	if errors.Is(err, exec.ErrDot) {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		return "", false
	}
	if runtime.GOOS == "windows" {
		// Go lowercases the PATHEXT extension it appends.
		ext := filepath.Ext(path)
		exts := strings.Split(os.Getenv("PATHEXT"), ";")
		if i := slices.IndexFunc(exts, func(e string) bool { return strings.EqualFold(e, ext) }); i >= 0 {
			path = strings.TrimSuffix(path, ext) + exts[i]
		}
	}
	return path, true
}

func codeEditors(*request) (any, error) {
	type tool struct {
		ID        string  `json:"id"`
		Name      string  `json:"name"`
		Installed bool    `json:"installed"`
		Path      *string `json:"path"`
	}
	var out []tool
	for _, e := range editors {
		t := tool{ID: e.id, Name: e.name}
		path, ok := e.installed()
		if !ok {
			path, ok = which(e.command)
		}
		if ok {
			t.Installed, t.Path = true, &path
		}
		out = append(out, t)
	}
	return out, nil
}

func editorPath(path string) string {
	home := paths.Home()
	if home == "" {
		return path
	}
	for _, prefix := range []string{"~/", "/~/"} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			return paths.Join(home, rest)
		}
	}
	return path
}

// openWithEditor starts the editor and does not wait for it. A failure to start
// is a 200 with the reason as text, as the Rust route answers it.
func openWithEditor(r *request) (any, error) {
	body, err := r.decode(object("OpenWithEditorRequest", field("path", jsonString), field("editor", editorIDs())))
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(editors, func(e editor) bool { return e.id == str(body, "editor") })
	return startEditor(editors[i].command, editorPath(str(body, "path"))), nil
}

func editorIDs() *jsonc.Type {
	ids := &jsonc.Type{Kind: jsonc.Enum}
	for _, e := range editors {
		ids.Variants = append(ids.Variants, e.id)
	}
	return ids
}

// startEditor runs command on path; the answer is why it did not start, or "".
func startEditor(command, path string) plainText {
	if runtime.GOOS == "windows" {
		command += ".exe" // Rust appends only this, never the rest of PATHEXT
	}
	cmd := exec.Command(command, path)
	if errors.Is(cmd.Err, exec.ErrDot) {
		cmd.Err = nil
	}
	if err := cmd.Start(); err != nil {
		reason := model.IOMessage(err)
		if errors.Is(err, exec.ErrNotFound) {
			reason = model.IOMessage(syscall.ENOENT)
			if runtime.GOOS == "windows" {
				reason = "program not found"
			}
		}
		return plainText("Failed to open editor: " + reason)
	}
	go cmd.Wait()
	return ""
}

// preferences has nothing stored yet.
func preferences(*request) (any, error) {
	return struct {
		CodeEditor *string `json:"code_editor"`
	}{}, nil
}
