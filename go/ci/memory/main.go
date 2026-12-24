// Command memory measures the peak resident set of `check skills --online` and
// `source diff` against 13 sources served from this process, over git and over
// GitHub REST with an empty cache, for the Go build and, when AGHUB_ORACLE is
// set, the released Rust binary. It fails when the Go build exceeds the budget.
// Run it from the module root: go run ./ci/memory
//
// Rust takes its certificate roots from the OS, and only Linux lets a variable
// (SSL_CERT_FILE) add one, so its REST numbers exist on Linux alone.
//
// "process" is the CLI itself (on Linux and macOS, the larger of it and its
// biggest git child). "tree" sums the CLI and the git processes it runs, sampled,
// which the in-process Rust fetch has no counterpart for.
package main

import (
	"bufio"
	"crypto/rand"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	budgetMB  = 64
	sources   = 13
	skills    = 4         // per source
	assetSize = 256 << 10 // two per skill, so one source is about 2 MB
	restAsset = 3 << 20   // 24 MB per source: holding one source whole breaks the budget
)

func main() {
	log.SetFlags(0)
	root, err := os.MkdirTemp("", "aghub-memory")
	check(err)
	// The sandbox is removed on the way out; a failure keeps it for a look.
	served := filepath.Join(root, "served")
	url := serve(served)

	goBin := filepath.Join(root, "aghub-go")
	if runtime.GOOS == "windows" {
		goBin += ".exe"
	}
	run(".", "go", "build", "-trimpath", "-ldflags", "-s -w", "-o", goBin, "./cmd/aghub-cli")
	restBin := strings.Replace(goBin, "aghub-go", "aghub-rest", 1)
	run(".", "go", "build", "-trimpath", "-ldflags", "-s -w", "-o", restBin, "./ci/memory/restcli")
	type build struct{ label, path string }
	bins, restBins := []build{{"go", goBin}}, []build{{"go", restBin}}
	// The Windows oracle takes the home from the OS, so only a disposable runner
	// may run it (the parity tests' rule).
	if oracle := os.Getenv("AGHUB_ORACLE"); oracle != "" && (runtime.GOOS != "windows" || os.Getenv("AGHUB_PARITY_REAL_HOME") == "1") {
		bins = append(bins, build{"rust", oracle})
		if runtime.GOOS == "linux" {
			restBins = append(restBins, build{"rust", oracle})
		}
	} else if os.Getenv("CI") != "" {
		log.Fatal("AGHUB_ORACLE is not usable, so there is no number to compare with")
	}

	// Windows takes the home from the OS, whatever HOME says, so the installed
	// skills go into the real profile: a disposable runner's, as for parity.
	home := filepath.Join(root, "home")
	if runtime.GOOS == "windows" {
		if os.Getenv("AGHUB_PARITY_REAL_HOME") != "1" {
			log.Fatal("on Windows this needs AGHUB_PARITY_REAL_HOME=1, on a disposable runner only")
		}
		home = os.Getenv("USERPROFILE")
		if _, err := os.Lstat(filepath.Join(home, ".claude")); err == nil {
			log.Fatalf("refusing to use the real profile: %s already has .claude", home)
		}
		defer os.RemoveAll(filepath.Join(home, ".claude"))
	}

	api := newGithub()
	caFile := filepath.Join(root, "ca.pem")
	write(caFile, string(api.ca))

	var lock, restLock []string
	for s := range sources {
		repo := map[string][]byte{}
		work := filepath.Join(root, "work", strconv.Itoa(s))
		for k := range skills {
			name := fmt.Sprintf("s%02d-%d", s, k)
			write(filepath.Join(work, "skills", name, "SKILL.md"), skillMD(name, "upstream"))
			for _, asset := range []string{"a.bin", "b.bin"} {
				data := make([]byte, assetSize)
				rand.Read(data)
				write(filepath.Join(work, "skills", name, asset), string(data))
				data = make([]byte, restAsset)
				rand.Read(data)
				repo["skills/"+name+"/"+asset] = data
			}
			repo["skills/"+name+"/SKILL.md"] = []byte(skillMD(name, "upstream"))
			// An older copy is installed, so every source has to be fetched.
			write(filepath.Join(home, ".claude", "skills", name, "SKILL.md"), skillMD(name, "installed"))
			row := func(kind, host string) string {
				return fmt.Sprintf(`%q:{"source":"o/r%d","sourceType":%q,"sourceUrl":"https://%s/o/r%d.git","skillPath":"skills/%s/SKILL.md","skillFolderHash":"","installedAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`,
					name, s, kind, host, s, name)
			}
			lock = append(lock, row("git", "fixture.invalid"))
			restLock = append(restLock, row("github", "github.com"))
		}
		api.add(s, repo)
		git := []string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}
		run(work, "git", "init", "-q", "-b", "main")
		run(work, "git", "add", "-A")
		run(work, "git", append(git, "commit", "-qm", "commit")...)
		run(root, "git", "clone", "-q", "--bare", work, filepath.Join(served, "o", fmt.Sprintf("r%d.git", s)))
	}
	write(filepath.Join(root, "gitconfig"), fmt.Sprintf("[url %q]\n\tinsteadOf = https://fixture.invalid/\n", url))

	env := os.Environ()
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home,
		"XDG_STATE_HOME": filepath.Join(root, "state"), "XDG_DATA_HOME": filepath.Join(root, "data"),
		"XDG_CONFIG_HOME": filepath.Join(root, "config"), "AGHUB_DATA_DIR": filepath.Join(root, "app"),
		"GIT_CONFIG_GLOBAL": filepath.Join(root, "gitconfig"), "GIT_CONFIG_NOSYSTEM": "1",
		"CLAUDE_CONFIG_DIR": "", "CODEX_HOME": "", "GITHUB_TOKEN": "", "GIT_PASSWORD": "",
	} {
		env = append(env, key+"="+value) // the last value wins
	}

	failed := false
	fmt.Printf("%-24s %-5s %-6s %10s %10s   (%d sources, budget %d MB)\n", "command", "from", "build", "process", "tree", sources, budgetMB)
	for _, c := range []struct {
		label, from, args string
		bins              []build
		lock              []string
		row               string // what the answer says once per row
		rows, blobs       int
	}{
		{"check skills", "git", "check skills --online --json -g", bins, lock, `"status": "updateAvailable"`, sources * skills, 0},
		{"source diff", "git", "source diff https://fixture.invalid/o/r0.git --json -g", bins, lock, `"scope": "global"`, 1, 0},
		{"check skills", "rest", "check skills --online --json -g", restBins, restLock, `"status": "updateAvailable"`, sources * skills, sources * skills * 3},
		{"source diff", "rest", "source diff o/r0 --json -g", restBins, restLock, `"state": "installedOutdated"`, skills, skills * 3},
	} {
		for _, bin := range c.bins {
			// A check that heals the lock would skip the next build's fetch, and a
			// warm cache its downloads.
			write(filepath.Join(root, "state", "skills", ".skill-lock.json"), `{"version":3,"skills":{`+strings.Join(c.lock, ",")+"}}")
			check(os.RemoveAll(filepath.Join(root, "app")))
			api.blobs.Store(0)
			cmd := exec.Command(bin.path, strings.Fields(c.args)...)
			cmd.Env, cmd.Dir = env, root
			if c.from == "rest" {
				cmd.Env = append(slices.Clone(env), "GITHUB_TOKEN=fixture", "AGHUB_MEMORY_CA="+caFile, "SSL_CERT_FILE="+caFile,
					"HTTPS_PROXY="+api.proxy, "https_proxy="+api.proxy, "NO_PROXY=", "no_proxy=")
			}
			var out, errs strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &errs
			process, tree, err := measure(cmd)
			if err != nil && !(bin.label == "rust" && c.from == "rest") {
				log.Fatalf("%s %s: %v\n%s%s", bin.label, c.args, err, out.String(), errs.String())
			}
			// A run that fetched nothing would be a meaningless number.
			rows, blobs := strings.Count(out.String(), c.row), int(api.blobs.Load())
			if rows != c.rows || blobs != c.blobs {
				why := fmt.Sprintf("%d of %d expected rows, %d of %d blobs over REST", rows, c.rows, blobs, c.blobs)
				if bin.label == "rust" && c.from == "rest" { // it did not trust the certificate
					fmt.Printf("%-24s %-5s %-6s not measured: %s\n", c.label, c.from, bin.label, why)
					continue
				}
				log.Fatalf("%s %s: %s\n%s%s", bin.label, c.args, why, out.String(), errs.String())
			}
			fmt.Printf("%-24s %-5s %-6s %7.1f MB %s\n", c.label, c.from, bin.label, mb(process), column(tree))
			if bin.label == "go" && (mb(process) > budgetMB || mb(tree) > budgetMB) {
				failed = true
			}
		}
	}
	if failed {
		log.Fatalf("the Go build exceeds %d MB; fixture kept at %s", budgetMB, root)
	}
	os.RemoveAll(root)
}

func mb(bytes int64) float64 { return float64(bytes) / (1 << 20) }

func column(tree int64) string {
	if tree == 0 {
		return "         -"
	}
	return fmt.Sprintf("%7.1f MB", mb(tree))
}

func skillMD(name, body string) string {
	return "---\nname: " + name + "\ndescription: d\n---\n" + body + "\n"
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func write(path, content string) {
	check(os.MkdirAll(filepath.Dir(path), 0o755))
	check(os.WriteFile(path, []byte(content), 0o644))
}

func run(dir, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

// serve is `git daemon` for upload-pack, which every Git install can do.
func serve(root string) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	go func() {
		for {
			conn, err := listener.Accept()
			check(err)
			go uploadPack(conn, root)
		}
	}()
	return "git://" + listener.Addr().String() + "/"
}

func uploadPack(conn net.Conn, root string) {
	defer conn.Close()
	in := bufio.NewReader(conn)
	head := make([]byte, 4)
	if _, err := io.ReadFull(in, head); err != nil {
		return
	}
	size, err := strconv.ParseUint(string(head), 16, 16)
	if err != nil || size < 4 {
		return
	}
	packet := make([]byte, size-4)
	if _, err := io.ReadFull(in, packet); err != nil {
		return
	}
	command, extra, _ := strings.Cut(string(packet), "\x00")
	repo, ok := strings.CutPrefix(command, "git-upload-pack /")
	if !ok {
		return
	}
	cmd := exec.Command("git", "upload-pack", "--strict", filepath.Join(root, filepath.FromSlash(repo)))
	if strings.Contains(extra, "version=2") {
		cmd.Env = append(os.Environ(), "GIT_PROTOCOL=version=2")
	}
	cmd.Stdin, cmd.Stdout, cmd.WaitDelay = in, conn, time.Second
	cmd.Run()
}
