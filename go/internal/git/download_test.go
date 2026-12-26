package git

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/ci/fakegithub"
)

// breakingServer is a repository whose pack requests end as mode says.
func breakingServer(t *testing.T, mode string) (url string) {
	t.Helper()
	root := t.TempDir()
	writeT(t, root+"/work/skills/a/SKILL.md", skillBody)
	if mode == "throttle" {
		noise := make([]byte, 60<<10) // does not compress
		rand.Read(noise)
		writeT(t, root+"/work/noise", string(noise))
	}
	gitT(t, root, "init", "-q", "-b", "main", "work")
	gitT(t, root+"/work", "add", "-A")
	gitT(t, root+"/work", "commit", "-q", "-m", "init")
	if mode == "malformed commit" {
		bad := "tree " + gitT(t, root+"/work", "rev-parse", "HEAD^{tree}") + "\nauthor x 1 +0000\ncommitter x 1 +0000\n\nbad\n"
		writeT(t, root+"/bad", bad)
		oid := gitT(t, root+"/work", "hash-object", "-t", "commit", "-w", "--literally", root+"/bad")
		gitT(t, root+"/work", "update-ref", "refs/heads/main", strings.TrimSpace(oid))
		mode = ""
	}
	gitT(t, root, "clone", "-q", "--bare", "work", "repos/r.git")
	backend := &cgi.Handler{
		Path: must(exec.LookPath("git")),
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + filepath.Join(root, "repos"), "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1"},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fakegithub.Break(w, r, mode, backend) {
			backend.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	return srv.URL + "/r.git"
}

func TestDownloadEndsAStallLongBeforeItsTime(t *testing.T) {
	url := breakingServer(t, "stall")
	start := time.Now()
	err := Download(context.Background(), nil, url)
	if took := time.Since(start); err == nil || !strings.Contains(err.Error(), "RPC failed") || took > 25*time.Second {
		t.Fatalf("after %v: %v", took, err)
	}
}

func TestDownloadTellsASlowNetworkFromABrokenOne(t *testing.T) {
	url := breakingServer(t, "trickle")
	defer func(d time.Duration) { DownloadTimeout = d }(DownloadTimeout)
	DownloadTimeout = 3 * time.Second
	err := Download(context.Background(), nil, url)
	if !errors.Is(err, ErrTooSlow) || strings.Contains(err.Error(), "RPC failed") {
		t.Fatal(err)
	}
}

// Above the low speed limit for longer than the low speed time.
func TestDownloadOnAThrottledLineIsSlowNotStalled(t *testing.T) {
	url := breakingServer(t, "throttle")
	defer func(d time.Duration) { DownloadTimeout = d }(DownloadTimeout)
	DownloadTimeout = 20 * time.Second
	if err := Download(context.Background(), nil, url); !errors.Is(err, ErrTooSlow) {
		t.Fatal(err)
	}
}

// What git says where the network is not to blame; logged for the table of the
// plugins' test.
func TestDownloadFailuresThatAreNotACutPack(t *testing.T) {
	for _, mode := range []string{"503", "malformed commit"} {
		t.Run(mode, func(t *testing.T) {
			url := breakingServer(t, mode)
			if mode == "malformed commit" {
				t.Setenv("GIT_CONFIG_COUNT", "1")
				t.Setenv("GIT_CONFIG_KEY_0", "transfer.fsckObjects")
				t.Setenv("GIT_CONFIG_VALUE_0", "true")
			}
			err := Download(context.Background(), nil, url)
			if err == nil {
				t.Fatal("downloaded")
			}
			t.Logf("%q", err)
		})
	}
}

// stubbedGit puts a shell script named git first on PATH; it ends in the real one.
func stubbedGit(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stub is a shell script")
	}
	dir := t.TempDir()
	writeT(t, dir+"/git", "#!/bin/sh\n"+script+"\nPATH=\"$REAL_PATH\" exec git \"$@\"\n")
	check(t, os.Chmod(dir+"/git", 0o755))
	t.Setenv("REAL_PATH", os.Getenv("PATH"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// git 2.8 to 2.13 has no "clone --no-tags".
func TestDownloadWorksWithAnOlderGit(t *testing.T) {
	url, _, _ := gitServer(t, "")
	stubbedGit(t, "case \" $* \" in *\" clone \"*\" --no-tags \"*) echo 'error: unknown option no-tags' >&2; exit 129;; esac")
	for _, ref := range []*string{nil, new("dev"), new("v1")} {
		if err := Download(context.Background(), ref, url); err != nil {
			t.Fatal(err)
		}
	}
}

// git removed its files by the time the disk is asked, so there is room again.
func TestDownloadOnAFullDiskBlamesTheDisk(t *testing.T) {
	stubbedGit(t, `case " $* " in *" clone "*|*" fetch "*) echo "fatal: write error: No space left on device" >&2; exit 128;; esac`)
	err := Download(context.Background(), nil, "https://example.invalid/r.git")
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindTempDirFailed {
		t.Fatal(err)
	}
}

func TestReasonHidesTheHomeDirectory(t *testing.T) {
	home := must(os.UserHomeDir())
	for _, at := range []string{home, filepath.ToSlash(home), strings.ReplaceAll(home, "/", `\`)} {
		if got := Reason(errors.New("fatal: bad config line 1 in file " + at + "/.gitconfig")); got != "fatal: bad config line 1 in file ~/.gitconfig" {
			t.Error(got)
		}
	}
}
