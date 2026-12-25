package git

// Reachability probes for `doctor --network`. They read only.

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// Answer is what one probed address answered.
type Answer struct {
	Status  int
	Host    string // where the redirects ended
	Headers http.Header
	// Interceptor is the authority that signed the certificate, when it is not a
	// public one: a proxy that reads the traffic.
	Interceptor string
}

// Browsers want proof from public authorities that a certificate was logged; a
// company's own authority has none to give.
var signedCertificateTimestamps = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}

func interceptor(state *tls.ConnectionState) string {
	if state == nil || len(state.PeerCertificates) == 0 || len(state.SignedCertificateTimestamps) > 0 {
		return ""
	}
	leaf := state.PeerCertificates[0]
	if slices.ContainsFunc(leaf.Extensions, func(e pkix.Extension) bool { return e.Id.Equal(signedCertificateTimestamps) }) {
		return ""
	}
	return leaf.Issuer.String()
}

// Probe requests address the way the downloads do, following redirects and
// reading no body. token is sent only to the address's own origin.
func Probe(method, address, token string) (Answer, error) {
	var auth *Credentials
	if token != "" {
		auth = &Credentials{Username: "x-access-token", Password: token}
	}
	res, err := webDo(time.Time{}, method, address, auth, "", false)
	if err != nil {
		return Answer{}, err
	}
	defer res.Body.Close()
	return Answer{res.StatusCode, res.Request.URL.Host, res.Header, interceptor(res.TLS)}, nil
}

// ProbeGit lists the refs of an https remote with the git program.
func ProbeGit(address string) error {
	ctx, cancel := context.WithTimeout(context.Background(), StallTimeout)
	defer cancel()
	if _, err := lsRemote(ctx, remoteFor(address)); err != nil {
		if ctx.Err() != nil {
			return archiveErr("no answer within %s", StallTimeout)
		}
		return archiveErr("%s", err)
	}
	return nil
}

// ProxyAuthSchemes is what the proxy asks for when it refuses a tunnel to
// target ("host:443"): "Basic", "NTLM", "Negotiate"… nil when it does not ask.
func ProxyAuthSchemes(proxy *url.URL, target string) []string {
	port := proxy.Port()
	switch {
	case port != "":
	case proxy.Scheme == "https":
		port = "443"
	default:
		port = "80"
	}
	address := net.JoinHostPort(proxy.Hostname(), port)
	conn, err := net.DialTimeout("tcp", address, StallTimeout)
	if err != nil {
		return nil
	}
	defer conn.Close()
	if proxy.Scheme == "https" {
		conn = tls.Client(conn, &tls.Config{ServerName: proxy.Hostname()})
	}
	conn.SetDeadline(time.Now().Add(StallTimeout))
	request := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\nUser-Agent: aghub\r\n"
	if proxy.User != nil {
		password, _ := proxy.User.Password()
		request += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(proxy.User.Username()+":"+password)) + "\r\n"
	}
	if _, err := io.WriteString(conn, request+"\r\n"); err != nil {
		return nil
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil
	}
	res.Body.Close()
	if res.StatusCode != http.StatusProxyAuthRequired {
		return nil
	}
	return challengeSchemes(res.Header)
}
