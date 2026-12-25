package api

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestMarketRefreshTimesOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nsleep 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := marketUpdateTimeout
	marketUpdateTimeout = 100 * time.Millisecond
	defer func() { marketUpdateTimeout = old }()
	s, _ := testServer(t, nil)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	expect(t, s, "POST", "/plugins-market/update", "", http.StatusGatewayTimeout,
		`"code":"PLUGIN_MARKET_UPDATE_TIMEOUT"`, "Timed out while updating plugin marketplaces")
	time.Sleep(3 * time.Second) // let the fake finish before its home goes
}

// A source that answers nothing ends at the deadline, git process and all.
func TestInstallFromASilentSourceTimesOut(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	closed := make(chan struct{}, 8)
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			// The copy ends when git lets go of the connection.
			go func() {
				io.Copy(io.Discard, conn)
				conn.Close()
				closed <- struct{}{}
			}()
		}
	}()
	old := installTimeout
	installTimeout = time.Second
	defer func() { installTimeout = old }()
	s, _ := testServer(t, nil)
	started := time.Now()
	body := `{"source":"git://` + silent.Addr().String() + `/r","agents":["claude"],"skills":["a"],"scope":"global"}`
	expect(t, s, "POST", "/skills/install", body, http.StatusRequestTimeout,
		`"code":"SKILLS_INSTALL_TIMEOUT"`, "Skills installation timed out after 5 minutes")
	if took := time.Since(started); took > 20*time.Second {
		t.Error("took ", took)
	}
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("git still holds the connection")
	}
}
