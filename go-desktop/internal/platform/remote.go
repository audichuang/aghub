package platform

import (
	"github.com/audichuang/aghub/go/remote"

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
