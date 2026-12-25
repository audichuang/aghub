package connections

import (
	"context"
	"errors"

	"github.com/audichuang/aghub/go/remote"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// SSH is the Backend that connects, over the system's ssh.
func SSH(m *remote.Manager) Backend { return ssh{m} }

type ssh struct{ m *remote.Manager }

// shown gives err the form the screens branch on.
func shown(err error) error {
	var e *remote.Error
	if errors.As(err, &e) {
		return &Error{logic.RemotePayload(*e)}
	}
	return err
}

func (s ssh) Connect(ctx context.Context, c logic.Connection) (logic.ConnectResult, error) {
	r, err := s.m.Connect(ctx, remote.Connection(c))
	return logic.ConnectResult(r), shown(err)
}

func (s ssh) ForceRedeploy(ctx context.Context, c logic.Connection) (logic.ConnectResult, error) {
	r, err := s.m.ForceRedeploy(ctx, remote.Connection(c))
	return logic.ConnectResult(r), shown(err)
}

func (s ssh) Disconnect(_ context.Context, id string) error { s.m.Disconnect(id); return nil }

func (s ssh) Status(_ context.Context, id string) (bool, error) { return s.m.Connected(id), nil }

func (s ssh) Test(ctx context.Context, c logic.Connection) (TestResult, error) {
	return TestResult(s.m.Test(ctx, remote.Connection(c))), nil
}

func (s ssh) Reinstall(ctx context.Context, c logic.Connection) (TestResult, error) {
	r, err := s.m.Reinstall(ctx, remote.Connection(c))
	return TestResult(r), shown(err)
}

func (s ssh) LocalAPIVersion(context.Context) (string, error) { return s.m.Version(), nil }

// InstallSourceAvailable is always true: without a binary at hand there is the
// release's package, and cargo.
func (ssh) InstallSourceAvailable(context.Context) (bool, error) { return true, nil }

func (ssh) SSHConfigHosts(context.Context) ([]SSHConfigHost, error) { return remote.Hosts() }

func (ssh) ListDirectories(ctx context.Context, c logic.Connection, path string) (DirectoryListing, error) {
	l, err := remote.ListDirectories(ctx, remote.Connection(c), path)
	return l, shown(err)
}

func (s ssh) OnDisconnected(fn func(id string)) func() { return s.m.OnDisconnected(fn) }
