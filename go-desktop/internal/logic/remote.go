package logic

// lib/remote-errors.ts.

import (
	"encoding/json"
	"regexp"
	"strings"
)

// remotePayload is the structured error of a remote connection.
type remotePayload struct {
	Kind           string  `json:"kind"`
	Stderr         *string `json:"stderr"`
	InstallHint    *string `json:"installHint"`
	RemoteVersion  *string `json:"remoteVersion"`
	RemotePlatform *string `json:"remotePlatform"`
	Hint           *string `json:"hint"`
	Message        *string `json:"message"`
}

func or(values ...*string) func(string) string {
	return func(fallback string) string {
		for _, v := range values {
			if v != nil {
				return *v
			}
		}
		return fallback
	}
}

// RemoteErrorMessage words the JSON of a remote error: a payload with a kind, a
// string, or anything else.
func RemoteErrorMessage(raw []byte) string {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		return text
	}
	var p remotePayload
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &p) != nil {
		return string(raw)
	}
	switch p.Kind {
	case "unreachable":
		return or(p.Stderr)("SSH connection failed.")
	case "remoteApiMissing":
		return or(p.InstallHint)("aghub-api is missing on the remote.")
	case "incompatible":
		return "Remote aghub-api version " + or(p.RemoteVersion)("unknown") + " is incompatible."
	case "crossPlatformRedeploy":
		return or(p.Hint)("Remote platform " + or(p.RemotePlatform)("unknown") + " differs from this desktop; cannot redeploy.")
	case "startTimeout":
		return "Remote aghub-api did not start in time."
	case "tunnelFailed":
		return or(p.Message)("SSH tunnel failed.")
	case "deployFailed":
		return or(p.Message)("Remote aghub-api install failed.")
	case "remoteDirectoryFailed":
		return or(p.Message)("Remote directory browsing failed.")
	case "alreadyConnecting":
		return "A connection attempt is already in progress."
	case "internal":
		return or(p.Message)("Internal remote connection error.")
	}
	return or(p.Message, p.Stderr, p.Hint)(string(raw))
}

var sshBlocked = regexp.MustCompile(`(?m)^ssh: connect to host .+ port \d+: (?:No route to host|Network is unreachable|Operation not permitted)\s*$`)

// SSHConnectionErrorMessage adds the local network hint to the ssh failures
// macOS causes by withholding that permission.
func SSHConnectionErrorMessage(message string, macOS bool, hint string) string {
	if macOS && hint != "" && sshBlocked.MatchString(message) {
		return message + "\n\n" + hint
	}
	return message
}

var ansi = regexp.MustCompile(`(?i)\x1B\[[0-9;]*[a-z]`)

// RemoteOutputSummary is the last line that says something.
func RemoteOutputSummary(output string) string {
	lines := strings.Split(ansi.ReplaceAllString(output, ""), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := trim(lines[i]); line != "" {
			return line
		}
	}
	return ""
}
