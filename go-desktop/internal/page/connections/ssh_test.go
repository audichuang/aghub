package connections

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
	"github.com/audichuang/aghub/go/remote"
)

// The test binary under the name ssh is an ssh to a machine whose aghub-api is
// the stub. go/internal/remote tests the scripts against a real sshd.
func TestMain(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "ssh" {
		fakeSSH(os.Args[1:])
	}
	os.Exit(m.Run())
}

func fakeSSH(args []string) {
	words := strings.Fields(args[len(args)-1])
	script, _ := base64.StdEncoding.DecodeString(words[slices.Index(words, "%s")+1])
	i := slices.Index(args, "-L")
	switch {
	case strings.Contains(string(script), "--capabilities"):
		fmt.Println("PLATFORM=Linux x86_64\naghub-api 2.44.1")
	case strings.Contains(string(script), "nohup"):
		fmt.Println("PID=4242\nPORT=8123")
	case strings.Contains(string(script), "-print0"):
		fmt.Print("PWD\t/home/dev\x00/home/dev/code\x00")
	case i >= 0:
		l, err := net.Listen("tcp4", strings.TrimSuffix(args[i+1], ":127.0.0.1:8123"))
		if err != nil {
			panic(err)
		}
		go http.Serve(l, stub.New(stub.Options{}))
		fmt.Println("TUNNEL=up")
		_, _ = io.Copy(io.Discard, os.Stdin)
	default: // an install
		fmt.Fprintln(os.Stderr, "disk full")
		os.Exit(1)
	}
	os.Exit(0)
}

func useFakeSSH(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "ssh"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dir := t.TempDir()
	if os.Link(self, filepath.Join(dir, name)) != nil {
		data, err := os.ReadFile(self)
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), data, 0o755)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// The screens over the real backend: connect, lose nothing, disconnect.
func TestScreensOverSSH(t *testing.T) {
	useFakeSSH(t)
	m := remote.New(remote.Options{Version: "2.44.3"})
	defer m.Close()
	h := open(t, &Fake{}, nil)
	h.m.backend = SSH(m)
	h.m.SetActive(h.vm.ID)
	for range 100 {
		if h.HasText("READY " + h.vm.ID) {
			break
		}
		h.settle()
	}
	h.see(t, "READY "+h.vm.ID)
	if !m.Connected(h.vm.ID) {
		t.Error("the screen is up without a connection")
	}
	h.m.Disconnect()
	for range 100 {
		if h.HasText("READY local") {
			break
		}
		h.settle()
	}
	h.see(t, "READY local")
	if m.Connected(h.vm.ID) {
		t.Error("still connected")
	}
}

func TestSSHAnswers(t *testing.T) {
	useFakeSSH(t)
	m := remote.New(remote.Options{Version: "2.44.3"})
	defer m.Close()
	b, c := SSH(m), logic.Connection{ID: "vm", SSHTarget: "vm"}

	r, err := b.Test(t.Context(), c)
	if err != nil || !r.Compatible || r.Message != "aghub-api 2.44.1 (compatible)" {
		t.Errorf("%+v %v", r, err)
	}
	l, err := b.ListDirectories(t.Context(), c, "~")
	if err != nil || l.Path != "/home/dev" || len(l.Entries) != 2 {
		t.Errorf("%+v %v", l, err)
	}
	_, err = b.Reinstall(t.Context(), c)
	if p := payload(err); p == nil || p.Kind != "deployFailed" || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("%v", err)
	}
	if _, err = b.Connect(t.Context(), c); err != nil {
		t.Error(err)
	}
	_, err = b.ForceRedeploy(t.Context(), c)
	if p := payload(err); p == nil || p.Kind != "alreadyConnecting" {
		t.Errorf("%v", err)
	}
	t.Setenv("PATH", t.TempDir())
	var e *Error
	if _, err = b.ListDirectories(t.Context(), c, "~"); !errors.As(err, &e) || e.Payload.Kind != "unreachable" {
		t.Errorf("%v", err)
	}
}
