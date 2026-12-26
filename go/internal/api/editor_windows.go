package api

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// editorCommand is command on path. Rust starts only <command>.exe, so VS Code,
// whose launcher on PATH is code.cmd, never opened.
func editorCommand(command, path string) (*exec.Cmd, error) {
	cmd := exec.Command(command+".exe", path)
	if errors.Is(cmd.Err, exec.ErrDot) {
		cmd.Err = nil
	}
	if cmd.Err == nil {
		return cmd, nil
	}
	// A script found in the working directory alone is ErrDot, and not run.
	script, err := exec.LookPath(command)
	if ext := strings.ToLower(filepath.Ext(script)); err != nil || ext != ".cmd" && ext != ".bat" {
		return cmd, nil // says "program not found"
	}
	return batchCommand(script, path)
}

// batchCommand runs a .cmd or .bat on path. Only cmd.exe can, and it reads its
// line as syntax: script and path go in the environment, which it expands once,
// inside quotes, so their &, % and ^ stay text.
func batchCommand(script, path string) (*exec.Cmd, error) {
	// A quote would end the quoting. No Windows file name has one.
	if strings.ContainsAny(path, "\"\r\n") {
		return nil, errors.New("not a file name")
	}
	if strings.HasSuffix(path, `\`) {
		path += "." // or the program reads \" as a quote
	}
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	cmd.SysProcAttr = &syscall.SysProcAttr{
		// /v:off keeps ! text where the registry turns delayed expansion on.
		CmdLine:       `cmd.exe /d /v:off /s /c ""%AGHUB_EDITOR%" "%AGHUB_EDITOR_PATH%""`,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	cmd.Env = append(cmd.Environ(), "AGHUB_EDITOR="+script, "AGHUB_EDITOR_PATH="+path)
	return cmd, nil
}
