// Command memory measures the peak resident set of `check skills --online`,
// `source diff`, `source sync` (first install and refresh) and `apply-update
// --outdated --yes` against 13 sources served from this process, over git and
// over GitHub REST with an empty cache, and against a 100 MB repository ZIP, for the Go build and, when AGHUB_ORACLE
// is set, the released Rust binary. It fails when the Go build exceeds the budget.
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
	budgetMB = 64
	sources  = 13
	skills   = 4       // per source
	asset    = 3 << 20 // two per skill: holding one 24 MB source whole breaks the budget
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
	// Built as ci/build.sh builds what ships.
	overlay, err := exec.Command("go", "run", "./ci/overlay").Output()
	check(err)
	compile := func(out, pkg string) {
		run(".", "go", "build", "-trimpath", "-overlay", strings.TrimSpace(string(overlay)), "-ldflags", "-s -w", "-o", out, pkg)
	}
	compile(goBin, "./cmd/aghub-cli")
	restBin := strings.Replace(goBin, "aghub-go", "aghub-rest", 1)
	compile(restBin, "./ci/memory/restcli")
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
		for _, dir := range written {
			if _, err := os.Lstat(filepath.Join(home, dir)); err == nil {
				log.Fatalf("refusing to use the real profile: %s already has %s", home, dir)
			}
		}
		defer func() {
			for _, dir := range written {
				os.RemoveAll(filepath.Join(home, dir))
			}
		}()
	}

	api := newGithub()
	caFile := filepath.Join(root, "ca.pem")
	write(caFile, string(api.ca))

	var lock, restLock, names []string
	for s := range sources {
		repo := map[string][]byte{}
		work := filepath.Join(root, "work", strconv.Itoa(s))
		for k := range skills {
			name := fmt.Sprintf("s%02d-%d", s, k)
			names = append(names, name)
			write(filepath.Join(work, "skills", name, "SKILL.md"), skillMD(name, "upstream"))
			for _, file := range []string{"a.bin", "b.bin"} {
				data := make([]byte, asset)
				rand.Read(data)
				write(filepath.Join(work, "skills", name, file), string(data))
				repo["skills/"+name+"/"+file] = data
			}
			repo["skills/"+name+"/SKILL.md"] = []byte(skillMD(name, "upstream"))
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
	var zipLock []string
	zipNames := api.addZip(filepath.Join(root, "big.zip"))
	for _, name := range zipNames {
		zipLock = append(zipLock, fmt.Sprintf(`%q:{"source":"o/big","sourceType":"github","sourceUrl":"https://github.com/o/big.git","skillPath":"skills/%s/SKILL.md","skillFolderHash":"","installedAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`,
			name, name))
	}
	names = append(names, zipNames...)
	noGit := filepath.Join(root, "no-git")
	check(os.MkdirAll(noGit, 0o755))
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
	const (
		install = " --install-missing --yes --json -g"
		refresh = " --update --yes --json -g"
		apply   = "apply-update skills --outdated --yes --json -g"
		applied = `"applied": true`
		updated = `"success": true`
	)
	for _, c := range []struct {
		label, from, args string
		bins              []build
		lock              []string // nil: nothing is installed
		row               string   // what the answer says once per row
		rows, blobs       int
	}{
		{"check skills", "git", "check skills --online --json -g", bins, lock, `"status": "updateAvailable"`, sources * skills, 0},
		{"source diff", "git", "source diff https://fixture.invalid/o/r0.git --json -g", bins, lock, `"scope": "global"`, 1, 0},
		{"source sync install", "git", "source sync https://fixture.invalid/o/r0.git" + install, bins, nil, applied, skills, 0},
		{"source sync refresh", "git", "source sync o/r0" + refresh, bins, lock, applied, skills, 0},
		{"apply-update --outdated", "git", apply, bins, lock, updated, sources * skills, 0},
		{"check skills", "rest", "check skills --online --json -g", restBins, restLock, `"status": "updateAvailable"`, sources * skills, sources * skills * 3},
		{"source diff", "rest", "source diff o/r0 --json -g", restBins, restLock, `"state": "installedOutdated"`, skills, skills * 3},
		{"source sync install", "rest", "source sync o/r0" + install, restBins, nil, applied, skills, skills * 3},
		{"source sync refresh", "rest", "source sync o/r0" + refresh, restBins, restLock, applied, skills, skills * 3},
		{"apply-update --outdated", "rest", apply, restBins, restLock, updated, sources * skills, sources * skills * 3},
		{"check skills", "zip", "check skills --online --json -g", restBins[:1], zipLock, `"status": "updateAvailable"`, zipSkills, 0},
		{"source sync install", "zip", "source sync o/big" + install, restBins[:1], nil, applied, zipSkills, 0},
		{"source sync refresh", "zip", "source sync o/big" + refresh, restBins[:1], zipLock, applied, zipSkills, 0},
		{"apply-update --outdated", "zip", apply, restBins[:1], zipLock, updated, zipSkills, 0},
	} {
		for _, bin := range c.bins {
			// Every build starts from the same world: a run heals or rewrites the
			// lock and the installed copies, and a warm cache skips downloads.
			for _, dir := range written {
				check(os.RemoveAll(filepath.Join(home, dir)))
			}
			check(os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
			if c.lock != nil { // an older copy of everything, so each source is fetched
				for _, name := range names {
					write(filepath.Join(home, ".claude", "skills", name, "SKILL.md"), skillMD(name, "installed"))
				}
			}
			write(filepath.Join(root, "state", "skills", ".skill-lock.json"), `{"version":3,"skills":{`+strings.Join(c.lock, ",")+"}}")
			check(os.RemoveAll(filepath.Join(root, "app")))
			api.blobs.Store(0)
			api.zips.Store(0)
			cmd := exec.Command(bin.path, strings.Fields(c.args)...)
			cmd.Env, cmd.Dir = env, root
			if c.from == "rest" {
				cmd.Env = append(slices.Clone(env), "GITHUB_TOKEN=fixture", "AGHUB_MEMORY_CA="+caFile, "SSL_CERT_FILE="+caFile,
					"HTTPS_PROXY="+api.proxy, "https_proxy="+api.proxy, "NO_PROXY=", "no_proxy=")
			}
			if c.from == "zip" { // no token, and no git on PATH
				cmd.Env = append(slices.Clone(env), "PATH="+noGit, "AGHUB_MEMORY_CA="+caFile,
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
			if c.from == "zip" && api.zips.Load() == 0 {
				log.Fatalf("%s %s: the ZIP was never downloaded\n%s%s", bin.label, c.args, out.String(), errs.String())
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

// written are the home directories a run changes.
var written = []string{".claude", ".aghub", ".agents"}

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
