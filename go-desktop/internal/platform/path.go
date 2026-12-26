package platform

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const pathDelimiter = "_SHELL_ENV_DELIMITER_"

// A profile may color what it prints around a variable.
var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// shellTimeout bounds a login shell that waits for something: the window must
// open anyway.
const shellTimeout = 10 * time.Second

// FixPath gives the process the login shell's PATH, as the Tauri build's
// fix-path-env does: an app opened from Finder has launchd's, without git,
// claude or the editors. On Windows the PATH is already the user's.
func FixPath() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	fallback := "/bin/sh"
	if runtime.GOOS == "darwin" {
		fallback = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), shellTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmp.Or(os.Getenv("SHELL"), fallback), "-ilc",
		`echo -n "`+pathDelimiter+`"; env; echo -n "`+pathDelimiter+`"; exit`)
	// Oh My Zsh would otherwise offer to update and wait.
	cmd.Env = append(os.Environ(), "DISABLE_AUTO_UPDATE=true")
	cmd.Dir, _ = os.UserHomeDir()
	// A job the profile leaves in the background keeps the pipe open.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	// What was printed counts, however the shell ended.
	parts := strings.Split(string(out), pathDelimiter)
	if len(parts) < 3 {
		return cmp.Or(err, errors.New("the login shell did not print its environment"))
	}
	for line := range strings.SplitSeq(ansiEscape.ReplaceAllString(parts[1], ""), "\n") {
		if path, ok := strings.CutPrefix(line, "PATH="); ok && path != "" {
			return os.Setenv("PATH", path)
		}
	}
	return errors.New("the login shell has no PATH")
}
