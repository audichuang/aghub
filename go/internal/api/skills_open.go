package api

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skills"
)

// Both routes act on the folder holding the path they are given, and answer a
// failure as 200 with the reason as text.

func openSkillFolder(r *request) (any, error) {
	ids := editorIDs()
	ids.Optional = true
	body, err := r.decode(object("OpenSkillFolderRequest", field("skill_path", jsonString), field("editor", ids)))
	if err != nil {
		return nil, err
	}
	if err := openPath(skills.ParentFolder(paths.Expand(str(body, "skill_path")))); err != nil {
		return plainText("Failed to open folder: " + err.Error()), nil
	}
	return plainText(""), nil
}

func editSkillFolder(r *request) (any, error) {
	body, err := r.decode(object("EditSkillFolderRequest", field("skill_path", jsonString)))
	if err != nil {
		return nil, err
	}
	folder := skills.ParentFolder(paths.Expand(str(body, "skill_path")))
	var names []string
	for _, e := range editors {
		if _, ok := e.installed(); ok {
			return startEditor(e.command, folder), nil
		}
		if _, ok := which(e.command); ok {
			return startEditor(e.command, folder), nil
		}
		names = append(names, e.name)
	}
	return plainText("No supported code editor found. Please install " + strings.Join(names, ", ") + "."), nil
}

// launcher is one way to hand a path to the desktop.
type launcher struct {
	argv []string
	env  string // one NAME=value added to the environment
}

// launchers are the open crate's, and whether a launcher that ran and failed
// lets the next one try.
func launchers(path string) ([]launcher, bool) {
	// An option-shaped path must stay a path.
	safe := path
	if strings.HasPrefix(path, "-") {
		safe = "." + string(os.PathSeparator) + path
	}
	switch runtime.GOOS {
	case "darwin":
		return []launcher{{argv: []string{"/usr/bin/open", "--", path}}}, false
	case "windows":
		const script = "$ErrorActionPreference = 'Stop'\n" +
			"if (Test-Path -LiteralPath $env:OPEN_RS_TARGET) {\n" +
			"    Invoke-Item -LiteralPath $env:OPEN_RS_TARGET\n" +
			"} else {\n" +
			"    Start-Process -FilePath $env:OPEN_RS_TARGET\n" +
			"}\n"
		return []launcher{
			{argv: []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script}, env: "OPEN_RS_TARGET=" + path},
			{argv: []string{"explorer.exe", safe}},
		}, false
	}
	var out []launcher
	for _, argv := range [][]string{{"xdg-open", safe}, {"gio", "open", safe}, {"gnome-open", safe},
		{"kde-open6", "--", path}, {"kde-open5", "--", path}, {"kde-open", "--", path}} {
		out = append(out, launcher{argv: argv})
	}
	return out, true
}

// openPath opens path with the desktop's handler. The first launcher that ran
// and failed is reported over one that could not start.
func openPath(path string) error {
	all, retry := launchers(path)
	var exited, unstarted error
	for _, l := range all {
		cmd := exec.Command(l.argv[0], l.argv[1:]...)
		if l.env != "" {
			cmd.Env = append(cmd.Environ(), l.env)
		}
		hideWindow(cmd)
		err := cmd.Run()
		if err == nil {
			return nil
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			if errors.Is(err, exec.ErrNotFound) {
				err = syscall.ENOENT
			}
			unstarted = errors.New(model.IOMessage(err))
			continue
		}
		quoted := make([]string, len(l.argv))
		for i, a := range l.argv {
			quoted[i] = strconv.Quote(a)
		}
		status := fmt.Sprintf("ExitStatus(ExitStatus(%d))", exit.ExitCode())
		if wait, ok := exit.Sys().(syscall.WaitStatus); ok && runtime.GOOS != "windows" {
			status = fmt.Sprintf("ExitStatus(unix_wait_status(%d))", waitValue(wait))
		}
		failure := fmt.Errorf("Launcher %s failed with %s", strings.Join(quoted, " "), status)
		if !retry {
			return failure
		}
		if exited == nil {
			exited = failure
		}
	}
	if exited != nil {
		return exited
	}
	return unstarted
}
