package platform

import (
	"github.com/audichuang/aghub/go/remote"
	"github.com/audichuang/aghub/go/server"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/connections"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
)

// remoteVersion is the aghub-api the app puts on other machines, and whose
// major.minor one there has to have. A release stamps its own with
// -ldflags "-X .../internal/platform.remoteVersion=X.Y.Z"; it has to be one
// whose package is published.
var remoteVersion = "2.44.3"

// connectOverSSH gives the pages the machines of the user, until the app quits.
func connectOverSSH() {
	m := remote.New(remote.Options{Version: remoteVersion})
	backend := connections.SSH(m)
	connections.DefaultBackend = backend
	project.ListRemoteDirectories = backend.ListDirectories
	app.OnQuit(m.Close)
}

// GitToken is the token in this machine's keyring for source, a
// connections.GitToken.
func GitToken(source string) (*logic.ForwardedToken, error) {
	t, ok := server.ResolveGitToken(source)
	if !ok {
		return nil, nil
	}
	return forwarded(t), nil
}

func forwarded(t server.ResolvedToken) *logic.ForwardedToken {
	out := &logic.ForwardedToken{Token: t.Token}
	if t.Host != "" {
		out.Origin = &logic.ResolvedOrigin{Scheme: t.Scheme, Host: t.Host}
		if t.Port != nil {
			port := int(*t.Port)
			out.Origin.Port = &port
		}
	}
	return out
}
