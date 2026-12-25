package git

// Windows' own HTTP stack, for the two things net/http cannot do: run a PAC
// script, and sign in to a proxy as the logged-in user (NTLM, Kerberos).

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winhttp              = windows.NewLazySystemDLL("winhttp.dll")
	winHTTPOpen          = winhttp.NewProc("WinHttpOpen")
	winHTTPSetTimeouts   = winhttp.NewProc("WinHttpSetTimeouts")
	winHTTPConnect       = winhttp.NewProc("WinHttpConnect")
	winHTTPOpenRequest   = winhttp.NewProc("WinHttpOpenRequest")
	winHTTPSetOption     = winhttp.NewProc("WinHttpSetOption")
	winHTTPSend          = winhttp.NewProc("WinHttpSendRequest")
	winHTTPReceive       = winhttp.NewProc("WinHttpReceiveResponse")
	winHTTPQueryHeaders  = winhttp.NewProc("WinHttpQueryHeaders")
	winHTTPQueryOption   = winhttp.NewProc("WinHttpQueryOption")
	winHTTPRead          = winhttp.NewProc("WinHttpReadData")
	winHTTPClose         = winhttp.NewProc("WinHttpCloseHandle")
	winHTTPProxyForURL   = winhttp.NewProc("WinHttpGetProxyForUrl")
	globalFree           = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
	winHTTPErrorMessages = map[syscall.Errno]string{
		12002: "timed out", 12005: "invalid URL", 12007: "the host name could not be resolved",
		12015: "the proxy did not accept the logged-in user", 12029: "could not connect", 12030: "the connection was closed",
		12152: "invalid answer from the server", 12166: "the PAC script has an error", 12167: "the PAC script could not be downloaded",
		12175: "the server's certificate is not trusted", 12180: "no proxy settings were found",
	}
)

const (
	accessNoProxy    = 1
	accessNamedProxy = 3

	autoProxyDetect    = 1
	autoProxyConfigURL = 2
	detectByDHCPAndDNS = 1 | 2

	flagSecure     = 0x00800000
	flagKeepEscape = 0x40 | 0x80 // the path is escaped already

	optionDisableFeature    = 63
	optionAutoLogonPolicy   = 77
	optionServerCertificate = 78
	disableCookies          = 1 // one source's cookies must not ride on another's request
	disableRedirects        = 2 // http.Client follows them, and drops tokens on the way
	logonToProxyOnly        = 3 // never offers the user to a web server

	queryRawHeaders = 22
)

// winCall is Call with the error only when the function says it failed.
//
//go:uintptrescapes
func winCall(proc *windows.LazyProc, args ...uintptr) (uintptr, error) {
	if err := proc.Find(); err != nil {
		return 0, err
	}
	result, _, err := proc.Call(args...)
	if result != 0 {
		return result, nil
	}
	var number syscall.Errno
	if errors.As(err, &number) {
		if text := winHTTPErrorMessages[number]; text != "" {
			return 0, errors.New(text)
		}
	}
	return 0, fmt.Errorf("%s: %w", proc.Name, err)
}

// sessions holds one per proxy, as connections are reused within a session: for
// a proxied download that is a sign-in for each of them.
var sessions struct {
	sync.Mutex
	byProxy map[string]uintptr
}

// session is for the proxy at host, "" for none.
func session(host string) (uintptr, error) {
	sessions.Lock()
	defer sessions.Unlock()
	if h, ok := sessions.byProxy[host]; ok {
		return h, nil
	}
	access, name := uintptr(accessNoProxy), (*uint16)(nil)
	if host != "" {
		var err error
		if name, err = windows.UTF16PtrFromString(host); err != nil {
			return 0, err
		}
		access = accessNamedProxy
	}
	h, err := winCall(winHTTPOpen, 0, access, uintptr(unsafe.Pointer(name)), 0, 0)
	if err != nil {
		return 0, err
	}
	stall := uintptr(StallTimeout.Milliseconds())
	if _, err := winCall(winHTTPSetTimeouts, h, stall, stall, stall, stall); err != nil {
		winHTTPClose.Call(h)
		return 0, err
	}
	if sessions.byProxy == nil {
		sessions.byProxy = map[string]uintptr{}
	}
	sessions.byProxy[host] = h
	return h, nil
}

type autoProxyOptions struct {
	flags, detect uint32
	config        *uint16
	reserved      uintptr
	reserved2     uint32
	logon         int32 // stays 0: the script's server is not offered the user
}

type proxyInfo struct {
	access        uint32
	proxy, bypass *uint16
}

type pacAnswer struct {
	proxy *url.URL
	err   error
	at    time.Time
}

// pacAnswers keeps what the script said per origin for settingsFor, failures too:
// the desktop app may start before the network does.
var pacAnswers sync.Map

// pacProxy is the proxy the system's script picks for target, nil for none.
// shortcut: the first one it lists, add failover when a script needs it.
func pacProxy(p SystemProxy, target *url.URL) (*url.URL, error) {
	origin := target.Scheme + "://" + target.Host + "/"
	key := fmt.Sprint(p.Detect, p.PAC, "\n", origin)
	if known, ok := pacAnswers.Load(key); ok && time.Since(known.(pacAnswer).at) < settingsFor {
		return known.(pacAnswer).proxy, known.(pacAnswer).err
	}
	proxy, err := askPAC(p, origin)
	pacAnswers.Store(key, pacAnswer{proxy, err, time.Now()})
	return proxy, err
}

func askPAC(p SystemProxy, target string) (*url.URL, error) {
	h, err := session("")
	if err != nil {
		return nil, err
	}
	var options autoProxyOptions
	if p.Detect { // tried first, as Windows does
		options.flags, options.detect = autoProxyDetect, detectByDHCPAndDNS
	}
	if p.PAC != "" {
		options.flags |= autoProxyConfigURL
		if options.config, err = windows.UTF16PtrFromString(p.PAC); err != nil {
			return nil, err
		}
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return nil, err
	}
	var info proxyInfo
	if _, err := winCall(winHTTPProxyForURL, h, uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(&options)), uintptr(unsafe.Pointer(&info))); err != nil {
		return nil, err
	}
	list := takeUTF16(info.proxy)
	takeUTF16(info.bypass)
	if info.access != accessNamedProxy || list == "" {
		return nil, nil
	}
	return proxyURL(strings.FieldsFunc(list, func(r rune) bool { return r == ';' || r == ' ' })[0])
}

// systemSignIn sends a GET or HEAD through proxy, signing in to it, and to
// nothing else, as the logged-in user.
var systemSignIn = func(req *http.Request, proxy *url.URL) (*http.Response, error) {
	type answer struct {
		res *http.Response
		err error
	}
	answers := make(chan answer, 1)
	body, to := io.Pipe()
	ctx := req.Context()
	stop := context.AfterFunc(ctx, func() { to.CloseWithError(ctx.Err()) })
	// The calls block and closing a handle under one is not allowed, so a
	// canceled request is left to end by itself, within the session's timeouts.
	go func() {
		defer stop()
		r, err := openWinRequest(req, proxy)
		if err != nil {
			answers <- answer{nil, err}
			return
		}
		defer r.close()
		res, err := r.do(req, proxy)
		if err != nil {
			answers <- answer{nil, err}
			return
		}
		if req.Method != http.MethodHead {
			res.Body = body
		}
		answers <- answer{res, nil}
		if req.Method != http.MethodHead {
			to.CloseWithError(r.copy(to, res.ContentLength))
		}
	}()
	select {
	case a := <-answers:
		return a.res, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type winRequest struct{ connection, request uintptr }

func (r winRequest) close() {
	for _, h := range []uintptr{r.request, r.connection} {
		if h != 0 {
			winHTTPClose.Call(h)
		}
	}
}

func openWinRequest(req *http.Request, proxy *url.URL) (r winRequest, err error) {
	port := proxy.Port()
	if port == "" {
		port = "80"
	}
	h, err := session(proxy.Hostname() + ":" + port)
	if err != nil {
		return r, err
	}
	flags, to := uintptr(flagKeepEscape|flagSecure), 443
	if req.URL.Scheme == "http" {
		flags, to = flagKeepEscape, 80
	}
	if p := req.URL.Port(); p != "" {
		if to, err = strconv.Atoi(p); err != nil {
			return r, err
		}
	}
	var texts [3]*uint16
	for i, s := range []string{req.URL.Hostname(), req.Method, req.URL.RequestURI()} {
		if texts[i], err = windows.UTF16PtrFromString(s); err != nil {
			return r, err
		}
	}
	defer func() {
		if err != nil {
			r.close()
		}
	}()
	if r.connection, err = winCall(winHTTPConnect, h, uintptr(unsafe.Pointer(texts[0])), uintptr(to), 0); err != nil {
		return r, err
	}
	if r.request, err = winCall(winHTTPOpenRequest, r.connection, uintptr(unsafe.Pointer(texts[1])),
		uintptr(unsafe.Pointer(texts[2])), 0, 0, 0, flags); err != nil {
		return r, err
	}
	for _, option := range [][2]uint32{{optionDisableFeature, disableCookies | disableRedirects}, {optionAutoLogonPolicy, logonToProxyOnly}} {
		if _, err = winCall(winHTTPSetOption, r.request, uintptr(option[0]), uintptr(unsafe.Pointer(&option[1])), 4); err != nil {
			return r, err
		}
	}
	return r, nil
}

func (r winRequest) do(req *http.Request, proxy *url.URL) (*http.Response, error) {
	var lines strings.Builder
	for name, values := range req.Header {
		for _, value := range values {
			if strings.ContainsAny(name+value, "\r\n\x00") {
				return nil, fmt.Errorf("invalid header field value for %q", name)
			}
			lines.WriteString(name + ": " + value + "\r\n")
		}
	}
	headers, err := windows.UTF16FromString(lines.String())
	if err != nil {
		return nil, err
	}
	if _, err := winCall(winHTTPSend, r.request, uintptr(unsafe.Pointer(&headers[0])), uintptr(len(headers)-1), 0, 0, 0, 0); err != nil {
		return nil, err
	}
	if _, err := winCall(winHTTPReceive, r.request, 0); err != nil {
		return nil, err
	}
	var size uint32
	winHTTPQueryHeaders.Call(r.request, queryRawHeaders, 0, 0, uintptr(unsafe.Pointer(&size)), 0)
	raw := make([]uint16, size/2+1)
	if _, err := winCall(winHTTPQueryHeaders, r.request, queryRawHeaders, 0, uintptr(unsafe.Pointer(&raw[0])), uintptr(unsafe.Pointer(&size)), 0); err != nil {
		return nil, err
	}
	res, err := http.ReadResponse(bufio.NewReader(strings.NewReader(windows.UTF16ToString(raw))), req)
	if err != nil {
		return nil, err
	}
	res.Body = http.NoBody
	if res.StatusCode == http.StatusProxyAuthRequired {
		return nil, &proxyRefusal{proxy, challengeSchemes(res.Header)}
	}
	res.TLS = r.tls()
	return res, nil
}

// tls names the server's certificate, which Windows has checked; nil without one.
func (r winRequest) tls() *tls.ConnectionState {
	var cert *windows.CertContext
	size := uint32(unsafe.Sizeof(cert))
	if _, err := winCall(winHTTPQueryOption, r.request, optionServerCertificate, uintptr(unsafe.Pointer(&cert)), uintptr(unsafe.Pointer(&size))); err != nil || cert == nil {
		return nil
	}
	defer windows.CertFreeCertificateContext(cert)
	parsed, err := x509.ParseCertificate(append([]byte(nil), unsafe.Slice(cert.EncodedCert, cert.Length)...))
	if err != nil {
		return nil
	}
	return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{parsed}}
}

// copy streams the body, of length bytes unless that is negative.
func (r winRequest) copy(to io.Writer, length int64) error {
	buffer := make([]byte, 32<<10)
	for total := int64(0); ; {
		var n uint32
		if _, err := winCall(winHTTPRead, r.request, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(unsafe.Pointer(&n))); err != nil {
			return err
		}
		if n == 0 {
			if length >= 0 && total != length {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		total += int64(n)
		if _, err := to.Write(buffer[:n]); err != nil {
			return err
		}
	}
}
