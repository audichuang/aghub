package main

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// signIn is the server's half of an NTLM or Negotiate sign-in, checked by Windows
// itself.
type signIn struct {
	credentials, context handle
	started              bool
}

type handle struct{ lower, upper uintptr }

type secBuffer struct {
	size, kind uint32
	data       *byte
}

type secBufferDesc struct {
	version, count uint32
	buffers        *secBuffer
}

var (
	secur32                  = windows.NewLazySystemDLL("secur32.dll")
	acquireCredentialsHandle = secur32.NewProc("AcquireCredentialsHandleW")
	acceptSecurityContext    = secur32.NewProc("AcceptSecurityContext")
	queryContextAttributes   = secur32.NewProc("QueryContextAttributesW")
)

const (
	inbound        = 1 // SECPKG_CRED_INBOUND
	tokenBuffer    = 2 // SECBUFFER_TOKEN
	forConnection  = 0x800
	nativeDREP     = 0x10
	continueNeeded = 0x90312
	attributeNames = 1
)

// accept takes the client's next token. It returns what to answer it, or the
// user once Windows accepted the sign-in.
func (s *signIn) accept(scheme string, token []byte) (reply []byte, user string, err error) {
	if len(token) == 0 {
		return nil, "", fmt.Errorf("empty token")
	}
	var expiry int64
	var previous *handle
	if s.started {
		previous = &s.context
	} else {
		name, err := windows.UTF16PtrFromString(scheme)
		if err != nil {
			return nil, "", err
		}
		if status, _, _ := acquireCredentialsHandle.Call(0, uintptr(unsafe.Pointer(name)), inbound, 0, 0, 0, 0,
			uintptr(unsafe.Pointer(&s.credentials)), uintptr(unsafe.Pointer(&expiry))); status != 0 {
			return nil, "", fmt.Errorf("AcquireCredentialsHandle: %#x", status)
		}
	}
	space := make([]byte, 64<<10)
	in := secBuffer{uint32(len(token)), tokenBuffer, &token[0]}
	out := secBuffer{uint32(len(space)), tokenBuffer, &space[0]}
	inDesc, outDesc := secBufferDesc{0, 1, &in}, secBufferDesc{0, 1, &out}
	var attributes uint32
	result, _, _ := acceptSecurityContext.Call(uintptr(unsafe.Pointer(&s.credentials)), uintptr(unsafe.Pointer(previous)),
		uintptr(unsafe.Pointer(&inDesc)), forConnection, nativeDREP, uintptr(unsafe.Pointer(&s.context)),
		uintptr(unsafe.Pointer(&outDesc)), uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&expiry)))
	switch status := uint32(result); status {
	case continueNeeded:
		s.started = true
		return space[:out.size], "", nil
	case 0:
		var name *uint16
		if status, _, _ := queryContextAttributes.Call(uintptr(unsafe.Pointer(&s.context)), attributeNames,
			uintptr(unsafe.Pointer(&name))); status != 0 {
			return nil, "", fmt.Errorf("QueryContextAttributes: %#x", status)
		}
		return nil, windows.UTF16PtrToString(name), nil
	}
	return nil, "", fmt.Errorf("AcceptSecurityContext: %#x", uint32(result))
}
