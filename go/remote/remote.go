// Package remote is the door to internal/remote for the module of the desktop
// app: aghub-api on other machines, over the system's ssh.
package remote

import (
	"context"

	"github.com/audichuang/aghub/go/internal/remote"
)

type (
	Connection       = remote.Connection
	DirectoryEntry   = remote.DirectoryEntry
	DirectoryListing = remote.DirectoryListing
	Error            = remote.Error
	Host             = remote.Host
	Manager          = remote.Manager
	Options          = remote.Options
	Result           = remote.Result
	TestResult       = remote.TestResult
)

// New returns a manager without connections. Close it before the app ends.
func New(o Options) *Manager { return remote.New(o) }

// Hosts are the aliases in ~/.ssh/config and what it includes.
func Hosts() ([]Host, error) { return remote.Hosts() }

// ListDirectories lists the folders in dir on the machine; "" is its home.
func ListDirectories(ctx context.Context, c Connection, dir string) (DirectoryListing, error) {
	return remote.ListDirectories(ctx, c, dir)
}
