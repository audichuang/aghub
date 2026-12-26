// Package remote runs an aghub-api on another machine through the system's ssh
// and tunnels to it: the port of crates/remote and of the desktop commands that
// use it. Nothing here speaks SSH itself.
//
// What the other machine answers is text to show, a number, or a path that only
// ever goes back to it, quoted. It never becomes a command or a path here.
package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Connection is a machine the user named.
type Connection struct {
	ID              string
	Label           string
	SSHTarget       string // whatever ssh takes: a host, user@host or an alias
	User            string // "" leaves it to ssh
	Port            *int
	RemoteAghubPath string // "" finds aghub-api where installs put it
}

// Error is a failure the app has a screen or a sentence for. Kind is one of
// unreachable, incompatible, tunnelFailed, deployFailed, alreadyConnecting and
// remoteDirectoryFailed; the other fields go with some of them.
//
// The fields are those of the desktop's logic.RemotePayload, which it converts to.
type Error struct {
	Kind           string
	Stderr         *string
	InstallHint    *string
	RemoteVersion  *string
	RemotePlatform *string
	Hint           *string
	Message        *string
}

func (e *Error) Error() string {
	for _, detail := range []*string{e.Stderr, e.Message, e.RemoteVersion} {
		if detail != nil {
			return e.Kind + ": " + *detail
		}
	}
	return e.Kind
}

func unreachable(stderr string) *Error { return &Error{Kind: "unreachable", Stderr: &stderr} }
func failed(kind, message string) *Error {
	return &Error{Kind: kind, Message: &message}
}

// aliveSeconds is how often ssh asks whether the machine is still there; a link
// that dropped without a word would otherwise hang for hours. Three go unheard.
var aliveSeconds = 15

// args is the command line of ssh for script. The "--" keeps a host that starts
// with a dash from being read as an option.
//
// The script reaches the login shell, which may be fish or zsh, as one base64
// word inside a fixed bash command, so no shell parses it but bash.
func (c Connection) args(script string, options ...string) []string {
	args := []string{
		"-T",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ServerAliveInterval=" + strconv.Itoa(aliveSeconds),
		"-o", "ServerAliveCountMax=3",
	}
	args = append(args, options...)
	if c.Port != nil {
		args = append(args, "-p", strconv.Itoa(*c.Port))
	}
	if c.User != "" {
		args = append(args, "-l", c.User)
	}
	word := base64.StdEncoding.EncodeToString([]byte(script))
	return append(args, "--", c.SSHTarget, `bash -lc 'eval "$(printf %s `+word+` | base64 -d)"'`)
}

// command prepares ssh, keeping what it says of itself in errs.
func command(ctx context.Context, args []string, errs *output) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "ssh", args...)
	hideWindow(cmd)
	cmd.Stderr = errs
	// Under the user's ControlPersist a first ssh leaves a master behind that
	// holds these pipes open.
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// output keeps what a machine may answer within bounds.
type output struct{ bytes.Buffer }

const maxOutput = 8 << 20

func (o *output) Write(p []byte) (int, error) {
	if o.Len()+len(p) > maxOutput {
		return 0, errors.New("too much output")
	}
	return o.Buffer.Write(p)
}

func (o *output) String() string { return strings.ToValidUTF8(o.Buffer.String(), "\uFFFD") }

type result struct {
	code           int // -1 when ssh did not run or was ended
	stdout, stderr string
}

// ssh runs script on the machine, giving it stdin, which may be nil.
func (c Connection) ssh(ctx context.Context, script string, stdin []byte) result {
	var out, errs output
	cmd := command(ctx, c.args(script), &errs)
	cmd.Stdout = &out
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	err := cmd.Run()
	r := result{stdout: out.String(), stderr: errs.String()}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		r.code, r.stderr = -1, "the connection was given up"
	case err == nil, errors.Is(err, exec.ErrWaitDelay), errors.As(err, &exit):
		r.code = cmd.ProcessState.ExitCode()
	default:
		r.code, r.stderr = -1, "ssh: "+err.Error()
	}
	return r
}

// unreachable reports that ssh itself failed: it exits with 255 for that, and
// with the script's own code otherwise.
func (r result) unreachable() bool { return r.code == 255 || r.code == -1 }

// detail is what the machine said, or that step failed when it said nothing.
func (r result) detail(step string) string {
	said := strings.TrimSpace(r.stderr)
	if said == "" {
		said = strings.TrimSpace(r.stdout)
	}
	if said == "" {
		return fmt.Sprintf("%s exited with status %d", step, r.code)
	}
	return said
}

// run is ssh for a step that has to succeed.
func (c Connection) run(ctx context.Context, step, script string, stdin []byte) (string, *Error) {
	r := c.ssh(ctx, script, stdin)
	switch {
	case r.unreachable():
		return "", unreachable(r.detail("ssh"))
	case r.code != 0:
		return "", failed("deployFailed", fmt.Sprintf("%s exited with status %d: %s", step, r.code, r.detail(step)))
	}
	return r.stdout, nil
}

// quote makes s one inert word of a shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// value is the rest of the first line of s that starts with key.
func value(s, key string) string {
	for line := range strings.Lines(s) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// number is value as a positive number of at most bits bits, 0 for anything else.
func number(s, key string, bits int) int {
	n, err := strconv.ParseUint(value(s, key), 10, bits)
	if err != nil {
		return 0
	}
	return int(n)
}
