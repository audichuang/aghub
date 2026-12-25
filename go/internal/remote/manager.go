package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options configures a Manager.
type Options struct {
	// Version is the aghub-api this app has inside. A machine has to run the
	// same major.minor.
	Version string
	// Binary is an aghub-api for this system to put on machines like it, "" for
	// none; $AGHUB_REMOTE_API_BINARY names another.
	Binary string
}

// Manager keeps the connections of the app. Its methods block and may be called
// from any goroutine.
type Manager struct {
	o       Options
	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup

	mu       sync.Mutex
	sessions map[string]*session // by connection id, from the first attempt to the end
	lost     map[*func(string)]bool
}

// Result is a connection that is up.
type Result struct {
	Port                         int // of this machine, on the loopback interface
	SupportsCredentialForwarding bool
}

// session is one connection: made, used and ended by a goroutine of its own.
type session struct {
	c      Connection
	cancel context.CancelFunc
	ready  chan struct{} // closed once it is up or failed, as result and err say
	result Result
	err    *Error
	done   chan struct{} // closed once nothing of it is left
}

// New returns a manager without connections. Close it before the app ends.
func New(o Options) *Manager {
	ctx, stop := context.WithCancel(context.Background())
	return &Manager{o: o, ctx: ctx, stop: stop, sessions: map[string]*session{}, lost: map[*func(string)]bool{}}
}

// Version is the aghub-api this app needs on a machine.
func (m *Manager) Version() string { return m.o.Version }

// Connect has an aghub-api running on c and a tunnel to it, or joins the attempt
// under way. Ending ctx ends the wait only: an install that takes minutes goes
// on for the next Connect, until Disconnect.
func (m *Manager) Connect(ctx context.Context, c Connection) (Result, error) {
	m.mu.Lock()
	s := m.sessions[c.ID]
	if s != nil && !s.of(c) {
		m.mu.Unlock()
		m.Disconnect(c.ID) // it leads where the user has since edited c not to
		return m.Connect(ctx, c)
	}
	if s == nil {
		s = m.start(c, m.ensure)
	}
	m.mu.Unlock()
	return s.wait(ctx)
}

// ForceRedeploy is Connect after putting this app's aghub-api on c. It refuses
// while the connection is up or being made.
func (m *Manager) ForceRedeploy(ctx context.Context, c Connection) (Result, error) {
	m.mu.Lock()
	if m.sessions[c.ID] != nil {
		m.mu.Unlock()
		return Result{}, &Error{Kind: "alreadyConnecting"}
	}
	s := m.start(c, m.reinstall)
	m.mu.Unlock()
	return s.wait(ctx)
}

// of reports that s leads to where c does.
func (s *session) of(c Connection) bool {
	return slices.Equal(s.c.args(""), c.args("")) && s.c.RemoteAghubPath == c.RemoteAghubPath
}

func (s *session) wait(ctx context.Context) (Result, error) {
	select {
	case <-s.ready:
		return s.result, plain(s.err)
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
}

// Disconnect ends the connection, or the attempt at it, and the server it
// started.
func (m *Manager) Disconnect(id string) {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id) // what connects from now on starts anew
	m.mu.Unlock()
	if s != nil {
		s.cancel()
		<-s.done
	}
}

// Connected reports that the connection is up.
func (m *Manager) Connected(id string) bool {
	m.mu.Lock()
	s := m.sessions[id]
	m.mu.Unlock()
	if s == nil {
		return false
	}
	select {
	case <-s.ready:
		return s.err == nil
	default:
		return false
	}
}

// OnDisconnected calls fn, on some goroutine, for every connection that ends on
// its own.
func (m *Manager) OnDisconnected(fn func(id string)) (off func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lost[&fn] = true
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.lost, &fn)
	}
}

// Close ends every connection. A machine that no longer answers holds the app's
// end up for a few seconds at most.
func (m *Manager) Close() {
	m.mu.Lock() // so that no session starts beside the wait
	m.stop()
	m.mu.Unlock()
	done := make(chan struct{})
	go func() { m.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(endTimeout + 2*time.Second):
	}
}

// start makes the session of c, with mu held. have gets a usable aghub-api onto
// the machine.
func (m *Manager) start(c Connection, have func(context.Context, Connection) (TestResult, *Error)) *session {
	ctx, cancel := context.WithCancel(m.ctx)
	s := &session{c: c, cancel: cancel, ready: make(chan struct{}), done: make(chan struct{})}
	m.sessions[c.ID] = s
	m.running.Go(func() {
		defer close(s.done)
		defer cancel()
		t, err := m.bringUp(ctx, c, s, have)
		if err != nil {
			s.err = err
			m.forget(c.ID, s)
			close(s.ready)
			return
		}
		close(s.ready)
		slog.Info("remote: connected", "connection", c.ID, "port", s.result.Port)
		select {
		case <-t.exited:
			slog.Warn("remote: the tunnel ended on its own", "connection", c.ID)
			m.forget(c.ID, s)
			m.mu.Lock()
			fns := slices.Collect(maps.Keys(m.lost))
			m.mu.Unlock()
			for _, fn := range fns {
				(*fn)(c.ID)
			}
			t.kill() // the machine may not have noticed
		case <-ctx.Done():
			m.forget(c.ID, s)
			t.end()
		}
	})
	return s
}

func (m *Manager) forget(id string, s *session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[id] == s {
		delete(m.sessions, id)
	}
}

func (m *Manager) bringUp(ctx context.Context, c Connection, s *session, have func(context.Context, Connection) (TestResult, *Error)) (*tunnel, *Error) {
	slog.Info("remote: connecting", "connection", c.ID, "version", m.o.Version)
	t, err := have(ctx, c)
	if err != nil {
		return nil, err
	}
	if !t.Compatible {
		return nil, &Error{Kind: "incompatible", RemoteVersion: t.APIVersion}
	}
	server, err := c.startServer(ctx)
	if err != nil {
		return nil, err
	}
	tunnel, err := c.openTunnel(ctx, server)
	if err != nil {
		return nil, err
	}
	s.result = Result{Port: tunnel.port, SupportsCredentialForwarding: t.SupportsCredentialForwarding}
	return tunnel, nil
}

// process is an aghub-api started on a machine.
type process struct{ pid, port int }

// startServer leaves an aghub-api running on the machine, its log where only the
// user can read it, once it said which port it got.
func (c Connection) startServer(ctx context.Context) (process, *Error) {
	// Given up halfway it would leave a server nobody knows of.
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer stop()
	name := strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
			return r
		}
		return -1
	}, c.ID)
	out, err := c.run(ctx, "remote start", c.findAPI()+`d="${XDG_RUNTIME_DIR:-$HOME/.cache/aghub}"
log="$d/aghub-api.`+name+`.log"
mkdir -p -m 700 -- "$d" && : >"$log" && chmod 600 "$log" || exit 1
nohup "$bin" --port 0 >"$log" 2>&1 </dev/null &
pid=$!
for i in {1..40}; do
	port="$(sed -n 's/^AGHUB_API_PORT=//p' "$log" | head -n 1)"
	if [ -n "$port" ]; then echo; echo "PID=$pid"; echo "PORT=$port"; exit 0; fi
	kill -0 $pid 2>/dev/null || break
	sleep 0.25
done
kill $pid 2>/dev/null
echo 'aghub-api did not report a port:' >&2
tail -c 2000 "$log" >&2
exit 1`, nil)
	if err != nil {
		return process{}, err
	}
	s := process{pid: number(out, "PID=", 31), port: number(out, "PORT=", 16)}
	if s.pid <= 1 || s.port == 0 {
		return process{}, failed("deployFailed", "the remote start did not say which process and port aghub-api has")
	}
	return s, nil
}

// kill is a script ending the server, unless its pid went to something else.
func (s process) kill() string {
	return fmt.Sprintf("ps -ww -o args= -p %[1]d | grep -q -e '--port 0$' && kill %[1]d", s.pid)
}

// tunnel is the ssh forwarding a local port to a server.
type tunnel struct {
	c      Connection
	server process
	port   int
	stdin  io.Closer
	stop   context.CancelFunc
	exited chan struct{} // closed once ssh has
	status string        // how, from then on
}

const (
	answerTimeout = 20 * time.Second // for the server behind a new tunnel
	endTimeout    = 5 * time.Second  // for the machine to end the server
)

// freePort is a port nobody listens on now. ssh refuses one taken since.
var freePort = func() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// openTunnel forwards a local port to the server and returns once the server
// answers through it. When that fails the server is ended.
//
// The two ends live and die together. The script beside the forward ends when
// the server does, and so does ssh; and it ends the server when its input
// closes, which the system sees to however this app ends.
func (c Connection) openTunnel(ctx context.Context, s process) (_ *tunnel, failure *Error) {
	ctx2, stop := context.WithCancel(context.WithoutCancel(ctx))
	t := &tunnel{c: c, server: s, stop: stop, exited: make(chan struct{})}
	defer func() {
		if failure != nil {
			t.stop()
			t.kill()
		}
	}()
	var err error
	if t.port, err = freePort(); err != nil {
		return nil, failed("tunnelFailed", err.Error())
	}
	var errs output
	cmd := command(ctx2, c.args(fmt.Sprintf(`echo; echo TUNNEL=up
exec 3<&0
cat <&3 >/dev/null &
while kill -0 %d 2>/dev/null && kill -0 $! 2>/dev/null; do sleep 1; done
kill $! 2>/dev/null
%s`, s.pid, s.kill()),
		"-o", "ExitOnForwardFailure=yes",
		// As a client of the user's ControlMaster this ssh would hand the forward
		// over and end at once (docs/history/remote.md).
		"-o", "ControlPath=none", "-o", "ControlMaster=no",
		"-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", t.port, s.port)), &errs)
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		t.stdin, err = cmd.StdinPipe()
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil, failed("tunnelFailed", "ssh: "+err.Error())
	}
	up := make(chan struct{})
	go func() {
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			if lines.Text() == "TUNNEL=up" {
				close(up)
				break
			}
		}
		_, _ = io.Copy(io.Discard, stdout)
		_ = cmd.Wait()
		t.status = result{code: cmd.ProcessState.ExitCode(), stderr: errs.String()}.detail("the ssh tunnel")
		close(t.exited)
	}()
	deadline := time.After(answerTimeout)
	// The script runs only once ssh has the port; before that, another program
	// may answer on it.
	select {
	case <-up:
	case <-t.exited:
	case <-ctx.Done():
	case <-deadline:
		return nil, failed("tunnelFailed", "ssh did not open the tunnel in time")
	}
	for {
		select {
		case <-t.exited:
			return nil, failed("tunnelFailed", t.status)
		case <-ctx.Done():
			return nil, unreachable("the connection was given up")
		case <-deadline:
			return nil, failed("tunnelFailed", "aghub-api does not answer through the ssh tunnel")
		default:
		}
		if answers(ctx, t.port) {
			return t, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// direct never asks a proxy for the loopback interface, nor keeps a connection.
var direct = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}

// answers reports that an aghub-api does, of the Rust build or of this one.
func answers(ctx context.Context, port int) bool {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+strconv.Itoa(port)+"/api/v1/agents/disabled", nil)
	if err != nil {
		return false
	}
	res, err := direct.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var body struct{ Agents *[]string }
	return res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body) == nil && body.Agents != nil
}

// end closes the tunnel, giving the machine a moment to end the server.
func (t *tunnel) end() {
	t.stdin.Close()
	select {
	case <-t.exited:
	case <-time.After(endTimeout):
		t.stop()
		<-t.exited
	}
}

// kill ends the server over an ssh of its own, for when the tunnel did not.
func (t *tunnel) kill() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	t.c.ssh(ctx, t.server.kill(), nil)
}
