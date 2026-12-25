// Command overlay writes the file for `go build -overlay` that the shipped
// builds use, and prints its name:
//
//	go build -overlay "$(go run ./ci/overlay)" ./cmd/aghub-cli
//
// It takes one global of the standard library's FIPS module, a 32 MiB scratch
// buffer, out of the program and allocates it when that module asks for entropy,
// which only FIPS mode does. As a global it is committed in every process, and
// Windows Defender, which reads the memory of a program it has not seen before,
// makes all of it resident: 32 MB on top of the peak.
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
	out, err := exec.Command("go", "env", "GOROOT").Output()
	check(err)
	source := filepath.Join(strings.TrimSpace(string(out)), "src", "crypto", "internal", "fips140", "drbg", "entropy_fips140.go")
	text, err := os.ReadFile(source)
	check(err)
	changed := string(text)
	for _, edit := range [][2]string{
		{"\nvar memory entropy.ScratchBuffer\n", "\n"},
		{"\tvar retries int\n", "\tmemory := new(entropy.ScratchBuffer)\n\tvar retries int\n"},
		{"entropy.Seed(&memory)", "entropy.Seed(memory)"},
	} {
		// A Go upgrade that changes the file must not silently ship without this.
		if !strings.Contains(changed, edit[0]) {
			log.Fatalf("%s no longer holds %q", source, edit[0])
		}
		changed = strings.ReplaceAll(changed, edit[0], edit[1])
	}
	dir, err := os.MkdirTemp("", "aghub-overlay")
	check(err)
	patched, overlay := filepath.Join(dir, "entropy.go"), filepath.Join(dir, "overlay.json")
	check(os.WriteFile(patched, []byte(changed), 0o644))
	data, err := json.Marshal(map[string]map[string]string{"Replace": {source: patched}})
	check(err)
	check(os.WriteFile(overlay, data, 0o644))
	fmt.Println(overlay)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
