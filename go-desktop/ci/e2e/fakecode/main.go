// A code editor that is an exe, unlike VS Code's code.cmd: it records what it
// was asked to open beside itself.
package main

import (
	"os"
	"path/filepath"
	"strings"
)

func main() {
	self, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	log, err := os.OpenFile(filepath.Join(filepath.Dir(self), "calls.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		os.Exit(1)
	}
	defer log.Close()
	if _, err := log.WriteString("code.exe " + strings.Join(os.Args[1:], " ") + "\n"); err != nil {
		os.Exit(1)
	}
}
