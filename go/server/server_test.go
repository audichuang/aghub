package server

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"testing"
)

// Embedding: the port is bound when Start returns, and ending the context stops
// the server.
func TestStartAndStop(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "AGHUB_DATA_DIR"} {
		t.Setenv(name, home)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	s, err := Start(ctx, Options{AppDataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	url := "http://127.0.0.1:" + strconv.Itoa(s.Port()) + "/api/v1/agents/disabled"
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(body) != `{"agents":[],"configured":false}` {
		t.Fatal(res.Status, string(body))
	}
	if _, err := Start(ctx, Options{Port: uint16(s.Port())}); err == nil {
		t.Error("the port was bound twice")
	}
	stop()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := http.Get(url); err == nil {
		t.Error("still serving")
	}
}

func TestNoKeyring(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "AGHUB_DATA_DIR"} {
		t.Setenv(name, home)
	}
	s, err := Start(context.Background(), Options{Keyring: NoKeyring})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	res, err := http.Get("http://127.0.0.1:" + strconv.Itoa(s.Port()) + "/api/v1/credentials")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatal(res.Status, string(body))
	}
}
