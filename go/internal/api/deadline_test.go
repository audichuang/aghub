package api

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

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
