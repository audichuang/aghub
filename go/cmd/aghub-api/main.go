// Command aghub-api is the Go port of the Rust aghub HTTP API server.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/audichuang/aghub/go/server"
)

// version is stamped with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal does not wait
	code := server.Main(ctx, os.Args[1:], os.Stdout, os.Stderr, version)
	stop()
	os.Exit(code)
}
