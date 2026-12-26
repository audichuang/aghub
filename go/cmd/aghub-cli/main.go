// Command aghub-cli is the Go port of the Rust aghub CLI.
package main

import (
	"os"
	"path/filepath"

	"github.com/audichuang/aghub/go/internal/cli"
)

func main() {
	cli.Program = filepath.Base(os.Args[0])
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
