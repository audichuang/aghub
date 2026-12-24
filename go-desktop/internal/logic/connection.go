package logic

// lib/connection-form.ts and lib/connection-logic.ts.

import (
	"fmt"
	"math"
	"slices"
	"strconv"
)

// Connection is a remote SSH connection as store.json keeps it. The local one
// is never stored.
type Connection struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	SSHTarget       string `json:"sshTarget"`
	User            string `json:"user,omitzero"`
	Port            *int   `json:"port,omitzero"`
	RemoteAghubPath string `json:"remoteAghubPath,omitzero"`
}

// LocalConnectionID names this machine.
const LocalConnectionID = "local"

var localConnection = Connection{ID: LocalConnectionID, Label: "Local"}

// MergeConnections puts the local connection before the stored ones.
func MergeConnections(remotes []Connection) []Connection {
	return slices.Concat([]Connection{localConnection}, remotes)
}

// ConnectionForm is the connection dialog as typed.
type ConnectionForm struct {
	Label           string `json:"label"`
	SSHTarget       string `json:"sshTarget"`
	User            string `json:"user"`
	Port            string `json:"port"`
	RemoteAghubPath string `json:"remoteAghubPath"`
}

// ConnectionFormErrors holds translation keys, "" when the field is fine.
type ConnectionFormErrors struct {
	Label     string `json:"label,omitzero"`
	SSHTarget string `json:"sshTarget,omitzero"`
	Port      string `json:"port,omitzero"`
}

func ValidateConnectionForm(f ConnectionForm) ConnectionFormErrors {
	var e ConnectionFormErrors
	if trim(f.Label) == "" {
		e.Label = "connRequiredLabel"
	}
	if trim(f.SSHTarget) == "" {
		e.SSHTarget = "connRequiredSshTarget"
	}
	if port := trim(f.Port); port != "" {
		if n := number(port); n != math.Trunc(n) || n < 1 || n > 65535 {
			e.Port = "connInvalidPort"
		}
	}
	return e
}

func IsConnectionFormValid(f ConnectionForm) bool {
	return ValidateConnectionForm(f) == ConnectionFormErrors{}
}

// FormToConnection is the connection a valid form describes, without an id.
func FormToConnection(f ConnectionForm) Connection {
	c := Connection{
		Label: trim(f.Label), SSHTarget: trim(f.SSHTarget),
		User: trim(f.User), RemoteAghubPath: trim(f.RemoteAghubPath),
	}
	if port := trim(f.Port); port != "" {
		if n := number(port); !math.IsNaN(n) && !math.IsInf(n, 0) {
			p := int(n)
			c.Port = &p
		}
	}
	return c
}

func ConnectionToForm(c Connection) ConnectionForm {
	f := ConnectionForm{Label: c.Label, SSHTarget: c.SSHTarget, User: c.User, RemoteAghubPath: c.RemoteAghubPath}
	if c.Port != nil {
		f.Port = strconv.Itoa(*c.Port)
	}
	return f
}

// BaseURLFromPort is the API of the aghub-api behind a local port.
func BaseURLFromPort(port int) string { return fmt.Sprintf("http://localhost:%d/api/v1", port) }

// ConnectResult is what connecting to a remote yields.
type ConnectResult struct {
	Port                         int  `json:"port"`
	SupportsCredentialForwarding bool `json:"supportsCredentialForwarding"`
}

// SupportsCredentialForwarding never holds for the local connection.
func SupportsCredentialForwarding(activeID string, server *ConnectResult) bool {
	return activeID != LocalConnectionID && server != nil && server.SupportsCredentialForwarding
}

// ConnectionQuery is the state of the connect request; Port is set once it
// answered.
type ConnectionQuery struct {
	IsError    bool `json:"isError"`
	IsPending  bool `json:"isPending"`
	IsFetching bool `json:"isFetching"`
	Port       *int `json:"data"`
}

// ProjectStatus is idle, connecting, connected or error.
func ProjectStatus(q ConnectionQuery) string {
	switch {
	case q.IsError:
		return "error"
	case q.Port != nil:
		return "connected"
	case q.IsPending || q.IsFetching:
		return "connecting"
	}
	return "idle"
}

// SelectConnectionView is pending, error, incompatible or ready.
func SelectConnectionView(status string, incompatible bool) string {
	switch {
	case status == "connected":
		return "ready"
	case status != "error":
		return "pending"
	case incompatible:
		return "incompatible"
	}
	return "error"
}
