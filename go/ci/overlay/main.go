// Command overlay writes the go build -overlay file the shipped builds use:
//
//	go build -overlay "$(go run ./ci/overlay file.json)" ./cmd/aghub-cli
//
// Run it from the module root.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 {
		log.Fatal("usage: overlay <file.json>")
	}
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		log.Fatal(err)
	}
	target := filepath.Join(strings.TrimSpace(string(out)), "src", "crypto", "internal", "fips140", "drbg", "entropy_fips140.go")
	// A Go upgrade that moves the file must not silently ship without this.
	if _, err := os.Stat(target); err != nil {
		log.Fatal(err)
	}
	replacement, err := filepath.Abs("ci/overlay/entropy_fips140.go.txt")
	if err != nil {
		log.Fatal(err)
	}
	data, err := json.Marshal(map[string]map[string]string{"Replace": {target: replacement}})
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[1], data, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println(os.Args[1])
}
