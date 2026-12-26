// Package server runs the aghub HTTP API on the loopback interface, embedded in
// the desktop app or as the aghub-api binary.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/api"
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/keyring"
	"github.com/audichuang/aghub/go/internal/model"
)

// Options configures a server. The zero value binds a free port and uses the
// shared app data directory.
type Options struct {
	Port       uint16    // 0 = a free one, see Server.Port
	AppDataDir string    // inference providers only; "" = the shared one
	Log        io.Writer // request lines and warnings, nil = none
	// Keyring opens the credential store, nil = the OS one. A test gives its
	// own or NoKeyring, so as not to reach the user's.
	Keyring func() (Keyring, error)
}

// Keyring is a credential store; Get answers ErrNoCredential for what it lacks.
type Keyring = keyring.Keyring

// ErrNoCredential means a Keyring has no such item.
var ErrNoCredential = keyring.ErrNotFound

// NoKeyring is an Options.Keyring that never opens a store: what needs one
// answers that it is unavailable.
func NoKeyring() (Keyring, error) { return nil, &keyring.Error{Unavailable: true} }

// Server is a running API server.
type Server struct {
	http *http.Server
	port int
	done chan struct{}
	err  error
}

// grace is how long a shutdown waits for the requests in flight before it ends
// their downloads and git processes. What they write is always finished.
const grace = 5 * time.Second

// Start binds 127.0.0.1 and serves in the background until ctx ends or Close is
// called. The port is bound when it returns.
func Start(ctx context.Context, o Options) (*Server, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(int(o.Port)))
	if err != nil {
		return nil, fmt.Errorf("binding failed: %s", model.IOMessage(err))
	}
	s := &Server{
		http: &http.Server{
			Handler: api.Handler(api.Config{AppDataDir: o.AppDataDir, Log: o.Log, Keyring: o.Keyring}),
			// "OPTIONS *" is a route that does not exist, as in Rust.
			DisableGeneralOptionsHandler: true,
			ReadHeaderTimeout:            30 * time.Second,
			IdleTimeout:                  2 * time.Minute,
		},
		port: listener.Addr().(*net.TCPAddr).Port,
		done: make(chan struct{}),
	}
	served := make(chan error, 1)
	go func() { served <- s.http.Serve(listener) }()
	go func() {
		defer close(s.done)
		select {
		case err := <-served:
			if !errors.Is(err, http.ErrServerClosed) {
				s.err = err
			}
		case <-ctx.Done():
			s.shutdown()
			<-served
		}
	}()
	return s, nil
}

// Port is the bound port.
func (s *Server) Port() int { return s.port }

// Done is closed once the server has stopped.
func (s *Server) Done() <-chan struct{} { return s.done }

// Wait blocks until the server has stopped and reports why, nil after a
// shutdown.
func (s *Server) Wait() error {
	<-s.done
	return s.err
}

// Close lets the requests in flight finish, without what they still wait for from
// the network after a few seconds, then stops.
func (s *Server) Close() error {
	s.shutdown()
	return s.Wait()
}

func (s *Server) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if s.http.Shutdown(ctx) != nil {
		defer git.Stop()()
		again, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		if s.http.Shutdown(again) != nil { // a client that sends or reads nothing
			s.http.Close()
		}
	}
	if c, ok := s.http.Handler.(io.Closer); ok {
		c.Close()
	}
}

// ResolvedToken is a stored git token and the origin it is pinned to.
type ResolvedToken = api.ResolvedToken

// ResolveGitToken is the stored token of source, for an app that forwards it to
// a remote server; false when there is none or the keyring cannot be read.
func ResolveGitToken(source string) (ResolvedToken, bool) {
	return api.ResolveGitToken(nil, source)
}

// ThroughProxy makes t get through company proxies as the server's own requests
// do, signing in as the logged-in Windows user included. It replaces t.Proxy; an
// app that picks the proxy another way sets that again before the first request.
func ThroughProxy(t *http.Transport) http.RoundTripper { return git.ThroughProxy(t) }

// ── the aghub-api binary ────────────────────────────────────────────────────

// Lines other programs read: the desktop's remote bring-up greps them out of
// the log.
const (
	portLine         = "AGHUB_API_PORT="
	capabilitiesLine = "AGHUB_API_CAPABILITIES=git-credential-forwarding"
)

type flags struct {
	port                  uint16
	version, capabilities bool
}

func parseFlags(args []string) (f flags, err error) {
	for i := 0; i < len(args); i++ {
		value, hasValue := strings.CutPrefix(args[i], "--port=")
		switch {
		case args[i] == "--version" || args[i] == "-V":
			f.version = true
			continue
		case args[i] == "--capabilities":
			f.capabilities = true
			continue
		case args[i] == "--port":
			if i++; i == len(args) {
				return f, errors.New("missing value for --port")
			}
			value = args[i]
		case !hasValue:
			return f, errors.New("unknown flag: " + args[i])
		}
		digits := value
		if len(digits) > 1 && digits[0] == '+' {
			digits = digits[1:]
		}
		port, err := strconv.ParseUint(digits, 10, 16)
		if err != nil {
			return f, errors.New("invalid port value: " + value)
		}
		f.port = uint16(port)
	}
	return f, nil
}

// Main is the aghub-api command: it serves until ctx ends and returns the exit
// code.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer, version string) int {
	f, err := parseFlags(args)
	switch {
	case err != nil:
		fmt.Fprintln(stderr, err)
		return 1
	case f.version:
		fmt.Fprintln(stdout, "aghub-api "+version)
		return 0
	case f.capabilities:
		fmt.Fprintln(stdout, capabilitiesLine)
		return 0
	}
	// Collect harder near 40 MB: a few 1 MB bodies at once would otherwise
	// double the heap. Not in Start, whose host process is not ours to tune.
	debug.SetMemoryLimit(40 << 20)
	// On a busy machine with many cores the heap outruns the collector.
	runtime.GOMAXPROCS(min(runtime.GOMAXPROCS(0), 4))
	s, err := Start(ctx, Options{Port: f.port, Log: stderr})
	if err == nil {
		// Only now is the port known, and known to be free.
		fmt.Fprintf(stdout, "%s%d\n", portLine, s.Port())
		err = s.Wait()
	}
	if err != nil {
		fmt.Fprintln(stderr, "server error: "+err.Error())
		return 1
	}
	return 0
}
