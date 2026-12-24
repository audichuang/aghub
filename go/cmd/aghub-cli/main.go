// Command aghub-cli is the Go port of the Rust aghub CLI.
package main

import (
	"os"

	"github.com/audichuang/aghub/go/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
