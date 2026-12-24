package connections

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// Fake is a Backend for tests and screenshots. Set the answers before it is
// used, or through Set while it is.
type Fake struct {
	// Port is where the "remote" API answers.
	Port       int
	Forwarding bool
	Version    string
	Hosts      []SSHConfigHost
	Listing    map[string]DirectoryListing // by requested path, "" for any other
	Result     TestResult
	Alive      bool
	NoSource   bool
	// Err is what the method of that name fails with.
	Err map[string]error
	// Hold keeps the method of that name waiting until the channel closes or
	// the call is given up.
	Hold map[string]chan struct{}

	mu    sync.Mutex
	calls []string
	lost  []*func(string)
}

// Set changes the fake while calls may be running.
func (f *Fake) Set(change func(*Fake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// Calls are the commands asked for, each as "name argument".
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// Lose is a tunnel dying on its own.
func (f *Fake) Lose(id string) {
	f.mu.Lock()
	fns := slices.Clone(f.lost)
	f.mu.Unlock()
	for _, fn := range fns {
		(*fn)(id)
	}
}

func (f *Fake) call(ctx context.Context, name string, args ...string) error {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(append([]string{name}, args...), " "))
	hold := f.Hold[name]
	f.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Err[name]
}

// describe is a connection as a command receives it.
func describe(c logic.Connection) string {
	port := 0
	if c.Port != nil {
		port = *c.Port
	}
	return fmt.Sprintf("id=%s label=%s sshTarget=%s user=%s port=%d path=%s", c.ID, c.Label, c.SSHTarget, c.User, port, c.RemoteAghubPath)
}

func (f *Fake) result() logic.ConnectResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	return logic.ConnectResult{Port: f.Port, SupportsCredentialForwarding: f.Forwarding}
}

func (f *Fake) Connect(ctx context.Context, c logic.Connection) (logic.ConnectResult, error) {
	if err := f.call(ctx, "connect_remote", c.ID); err != nil {
		return logic.ConnectResult{}, err
	}
	return f.result(), nil
}

func (f *Fake) ForceRedeploy(ctx context.Context, c logic.Connection) (logic.ConnectResult, error) {
	if err := f.call(ctx, "force_redeploy_remote", c.ID); err != nil {
		return logic.ConnectResult{}, err
	}
	return f.result(), nil
}

func (f *Fake) Disconnect(ctx context.Context, id string) error {
	return f.call(ctx, "disconnect_remote", id)
}

func (f *Fake) Status(ctx context.Context, id string) (bool, error) {
	err := f.call(ctx, "remote_status", id)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Alive, err
}

func (f *Fake) test(ctx context.Context, name string, c logic.Connection) (TestResult, error) {
	if err := f.call(ctx, name, describe(c)); err != nil {
		return TestResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Result, nil
}

func (f *Fake) Test(ctx context.Context, c logic.Connection) (TestResult, error) {
	return f.test(ctx, "test_connection", c)
}

func (f *Fake) Reinstall(ctx context.Context, c logic.Connection) (TestResult, error) {
	return f.test(ctx, "reinstall_remote_api", c)
}

func (f *Fake) LocalAPIVersion(ctx context.Context) (string, error) {
	err := f.call(ctx, "local_api_version")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Version, err
}

func (f *Fake) InstallSourceAvailable(ctx context.Context) (bool, error) {
	err := f.call(ctx, "remote_install_source_available")
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.NoSource, err
}

func (f *Fake) SSHConfigHosts(ctx context.Context) ([]SSHConfigHost, error) {
	if err := f.call(ctx, "list_ssh_config_hosts"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.Hosts), nil
}

func (f *Fake) ListDirectories(ctx context.Context, c logic.Connection, path string) (DirectoryListing, error) {
	if err := f.call(ctx, "list_remote_directories", c.ID, path); err != nil {
		return DirectoryListing{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if l, ok := f.Listing[path]; ok {
		return l, nil
	}
	return f.Listing[""], nil
}

func (f *Fake) OnDisconnected(fn func(string)) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry := &fn
	f.lost = append(f.lost, entry)
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.lost = slices.DeleteFunc(f.lost, func(x *func(string)) bool { return x == entry })
	}
}
