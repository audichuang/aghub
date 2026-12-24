// Package connections is the SSH connections of the app: the switcher in the
// sidebar, the screens shown while a remote is not ready, the dialog managing
// them and the remote directory picker.
package connections

// components/manage-connections-dialog.tsx, connection-switcher.tsx,
// connection-gate.tsx and providers/connection.tsx.

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// Backend is what the React app asks src-tauri (crates/remote) for. Each method
// names its command; an error of the command is an *Error. The methods block
// and are called off the UI thread.
type Backend interface {
	// Connect is connect_remote {connection} -> {port, supportsCredentialForwarding}.
	// It reuses a live tunnel.
	Connect(ctx context.Context, c logic.Connection) (logic.ConnectResult, error)
	// ForceRedeploy is force_redeploy_remote {connection} -> as Connect.
	ForceRedeploy(ctx context.Context, c logic.Connection) (logic.ConnectResult, error)
	// Disconnect is disconnect_remote {connectionId} -> ().
	Disconnect(ctx context.Context, id string) error
	// Status is remote_status {connectionId} -> bool, true while the tunnel lives.
	Status(ctx context.Context, id string) (bool, error)
	// Test is test_connection {connection} -> TestResult.
	Test(ctx context.Context, c logic.Connection) (TestResult, error)
	// Reinstall is reinstall_remote_api {connection} -> TestResult.
	Reinstall(ctx context.Context, c logic.Connection) (TestResult, error)
	// LocalAPIVersion is local_api_version -> string.
	LocalAPIVersion(ctx context.Context) (string, error)
	// InstallSourceAvailable is remote_install_source_available -> bool.
	InstallSourceAvailable(ctx context.Context) (bool, error)
	// SSHConfigHosts is list_ssh_config_hosts -> [{alias, hostName?}].
	SSHConfigHosts(ctx context.Context) ([]SSHConfigHost, error)
	// ListDirectories is list_remote_directories {connection, path} -> {path, entries}.
	ListDirectories(ctx context.Context, c logic.Connection, path string) (DirectoryListing, error)
	// OnDisconnected is the event remote-disconnected {connectionId}: a tunnel
	// died on its own. fn may run on any goroutine; stop ends the calls.
	OnDisconnected(fn func(id string)) (stop func())
}

type TestResult struct {
	Reachable                    bool    `json:"reachable"`
	APIPresent                   bool    `json:"apiPresent"`
	APIVersion                   *string `json:"apiVersion"`
	Compatible                   bool    `json:"compatible"`
	Message                      string  `json:"message"`
	SupportsCredentialForwarding bool    `json:"supportsCredentialForwarding"`
	InstallAttempted             bool    `json:"installAttempted"`
	InstallSucceeded             bool    `json:"installSucceeded"`
	InstallMessage               *string `json:"installMessage"`
}

type SSHConfigHost struct {
	Alias    string `json:"alias"`
	HostName string `json:"hostName,omitzero"`
}

type DirectoryEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type DirectoryListing struct {
	Path    string           `json:"path"`
	Entries []DirectoryEntry `json:"entries"`
}

// Error is the RemoteError of a command.
type Error struct{ Payload logic.RemotePayload }

func (e *Error) Error() string {
	raw, _ := json.Marshal(e.Payload)
	return logic.RemoteErrorMessage(raw)
}

// payload reads the RemoteError in err, nil when it is another error.
func payload(err error) *logic.RemotePayload {
	var e *Error
	if errors.As(err, &e) {
		return &e.Payload
	}
	return nil
}

// ErrUnavailable is every answer of the build without SSH.
var ErrUnavailable = errors.New("SSH is not available")

// Unavailable is the Backend until the SSH side is ported: nothing connects and
// nothing pretends to.
type Unavailable struct{}

func (Unavailable) Connect(context.Context, logic.Connection) (logic.ConnectResult, error) {
	return logic.ConnectResult{}, ErrUnavailable
}

func (Unavailable) ForceRedeploy(context.Context, logic.Connection) (logic.ConnectResult, error) {
	return logic.ConnectResult{}, ErrUnavailable
}

func (Unavailable) Disconnect(context.Context, string) error { return nil }

func (Unavailable) Status(context.Context, string) (bool, error) { return false, nil }

func (Unavailable) Test(context.Context, logic.Connection) (TestResult, error) {
	return TestResult{}, ErrUnavailable
}

func (Unavailable) Reinstall(context.Context, logic.Connection) (TestResult, error) {
	return TestResult{}, ErrUnavailable
}

func (Unavailable) LocalAPIVersion(context.Context) (string, error) { return "", ErrUnavailable }

func (Unavailable) InstallSourceAvailable(context.Context) (bool, error) { return false, nil }

func (Unavailable) SSHConfigHosts(context.Context) ([]SSHConfigHost, error) {
	return nil, ErrUnavailable
}

func (Unavailable) ListDirectories(context.Context, logic.Connection, string) (DirectoryListing, error) {
	return DirectoryListing{}, ErrUnavailable
}

func (Unavailable) OnDisconnected(func(string)) func() { return func() {} }
