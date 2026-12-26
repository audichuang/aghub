package connections

import (
	"context"
	"errors"
	"log"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

const isDarwin = runtime.GOOS == "darwin"

const local = logic.LocalConnectionID

// DefaultBackend is what Mount talks to.
var DefaultBackend Backend = Unavailable{}

// GitToken finds the git tokens of this machine that a remote is sent; nil
// sends none.
var GitToken logic.TokenResolver

var managers sync.Map // *page.Env -> *Manager

// Manager holds which host the app reads from. It is used on the UI thread.
type Manager struct {
	e       *page.Env
	window  *ui.Context
	backend Backend
	local   *api.Client
	// switched tells the frame which API the pages read from now.
	switched func(*api.Client)

	active logic.Connection // as it was when chosen
	gen    int              // counts switches: what shows pages is remade

	seq     int // counts connect attempts: a superseded answer is dropped
	cancel  context.CancelFunc
	pending bool
	result  *logic.ConnectResult
	err     error
	since   time.Time

	disconnecting bool

	// Of the incompatible screen.
	confirm      *ui.Signal[bool]
	redeploying  bool
	redeployErr  error
	version      string
	noSource     bool
	versionAsked bool

	dialog *dialog
}

// Mount makes the manager of e's window. The window's view calls it once, after
// e.Mount; switched is called with the API to read from after every change.
func Mount(e *page.Env, switched func(*api.Client)) *Manager {
	m := &Manager{
		e: e, window: ui.Current(), backend: DefaultBackend, local: e.API, switched: switched,
		active: logic.Connection{ID: local}, confirm: ui.NewSignal(false),
	}
	managers.Store(e, m)
	stop := m.backend.OnDisconnected(func(id string) { e.Post(func() { m.lost(id) }) })
	ui.OnCleanup(func() {
		stop()
		m.abandon()
		managers.Delete(e)
	})
	// The event of a dead tunnel may have been missed while the window was away.
	active := ui.Current().WindowActive()
	ui.Watch(active.Get, func(now, was bool) {
		if now && !was {
			m.checkAlive()
		}
	})
	m.dialog = newDialog(m)
	m.confirmRedeploy()
	return m
}

// For is the manager Mount made for e, nil without one.
func For(e *page.Env) *Manager {
	m, _ := managers.Load(e)
	manager, _ := m.(*Manager)
	return manager
}

// Active is the chosen connection, with the label it has now.
func (m *Manager) Active() logic.Connection {
	if c, ok := m.find(m.e.Connection); ok {
		return c
	}
	return m.active
}

func (m *Manager) find(id string) (logic.Connection, bool) {
	for _, c := range m.e.Connections() {
		if c.ID == id {
			return c, true
		}
	}
	return logic.Connection{}, false
}

func (m *Manager) label(c logic.Connection) string {
	if c.ID == local {
		return m.e.T.T("connLocal")
	}
	return c.Label
}

// Status is idle, connecting, connected or error.
func (m *Manager) Status() string {
	m.e.Version()
	if m.e.Connection == local {
		return "connected"
	}
	q := logic.ConnectionQuery{IsError: m.err != nil, IsPending: m.result == nil && m.err == nil, IsFetching: m.pending}
	if m.result != nil {
		q.Port = &m.result.Port
	}
	return logic.ProjectStatus(q)
}

// view is pending, error, incompatible or ready.
func (m *Manager) view() string {
	p := payload(m.err)
	return logic.SelectConnectionView(m.Status(), p != nil && p.Kind == "incompatible")
}

// SupportsCredentialForwarding reports that the connected host takes the git
// token header.
func (m *Manager) SupportsCredentialForwarding() bool {
	return logic.SupportsCredentialForwarding(m.e.Connection, m.result)
}

func (m *Manager) abandon() {
	m.seq++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

// SetActive switches to the connection id, dropping what was read from the
// host being left.
func (m *Manager) SetActive(id string) {
	if id == m.e.Connection {
		return
	}
	c, ok := m.find(id)
	if !ok {
		return
	}
	m.abandon()
	m.active, m.gen = c, m.gen+1
	m.pending, m.result, m.err = false, nil, nil
	m.redeploying, m.redeployErr, m.versionAsked, m.version, m.noSource = false, nil, false, "", false
	m.confirm.Set(false)
	m.e.Switch(id)
	if id == local {
		m.serve(m.local)
		return
	}
	m.since = m.window.Now()
	m.connect()
}

func (m *Manager) serve(client *api.Client) {
	m.e.Serve(client)
	if m.switched != nil {
		m.switched(client)
	}
}

// Retry connects the active remote again, its error staying up meanwhile.
func (m *Manager) Retry() {
	if m.e.Connection != local && !m.pending {
		m.redeployErr = nil
		m.connect()
	}
}

func (m *Manager) connect() {
	m.abandon()
	seq, c, id := m.seq, m.Active(), m.e.Connection
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.pending = cancel, true
	m.e.Changed()
	go func() {
		res, err := m.backend.Connect(ctx, c)
		m.e.Post(func() {
			if seq != m.seq {
				return
			}
			m.pending, m.err = false, err
			if err != nil {
				// The id only: an ssh message names the host and the user.
				log.Printf("connection %s: connect failed", id)
				return
			}
			m.connected(res)
		})
	}()
}

func (m *Manager) connected(res logic.ConnectResult) {
	m.result, m.err = &res, nil
	client := api.New(logic.BaseURLFromPort(res.Port))
	if GitToken != nil && m.SupportsCredentialForwarding() {
		client.GitTokens = logic.GitTokens(GitToken)
	}
	m.serve(client)
}

// Disconnect closes the active remote's tunnel and goes back to this machine.
func (m *Manager) Disconnect() {
	id := m.e.Connection
	if id == local || m.disconnecting {
		return
	}
	m.disconnecting = true
	m.e.Changed()
	go func() {
		err := m.backend.Disconnect(context.Background(), id)
		m.e.Post(func() {
			m.disconnecting = false
			if err != nil {
				m.toast(kit.StatusDanger, m.message(err))
			}
			if m.e.Connection == id {
				m.SetActive(local)
			}
		})
	}()
}

// lost is a tunnel that died on its own.
func (m *Manager) lost(id string) {
	log.Printf("connection %s: tunnel disconnected", id)
	if id != m.e.Connection || id == local {
		return
	}
	o := kit.ToastOptions{Status: kit.StatusDanger, Title: m.e.T.T("connDisconnectedToast"), Description: m.e.T.T("connDisconnectedToastDesc")}
	if _, ok := m.find(id); ok {
		o.Action, o.OnAction = m.e.T.T("connReconnect"), func() { m.SetActive(id) }
	}
	m.e.Toast(o)
	m.SetActive(local)
}

// checkAlive drops a connected remote whose tunnel is gone. One still being
// connected has no tunnel to ask about yet.
func (m *Manager) checkAlive() {
	id, seq := m.e.Connection, m.seq
	if id == local || m.result == nil || m.pending {
		return
	}
	go func() {
		alive, err := m.backend.Status(context.Background(), id)
		m.e.Post(func() {
			if err == nil && !alive && seq == m.seq {
				log.Printf("connection %s: tunnel gone, back to local", id)
				m.SetActive(local)
			}
		})
	}()
}

// message words the error of a command.
func (m *Manager) message(err error) string {
	if errors.Is(err, ErrUnavailable) {
		return "SSH: " + m.e.T.T("notAvailable")
	}
	return err.Error()
}

// hinted adds the local network hint to the ssh failures macOS causes by
// withholding that permission.
func (m *Manager) hinted(message string) string {
	return logic.SSHConnectionErrorMessage(message, isDarwin, m.e.T.T("connMacLocalNetworkHint"))
}

func (m *Manager) toast(status kit.Status, title string) {
	m.e.Toast(kit.ToastOptions{Status: status, Title: title})
}

// key names what a part of the frame is made of, to remake it when that changes.
func (m *Manager) key(parts ...string) string {
	return strconv.Itoa(m.gen) + "\x00" + strings.Join(parts, "\x00")
}
