package git

// Go reads proxies from the environment only. Company machines usually set them
// in the system settings, so those apply when the environment names none. PAC
// scripts and signing in to a proxy as the logged-in user are left to Windows'
// own HTTP stack; elsewhere they are not supported and `doctor --network` says so.

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// SystemProxy is what the operating system is set to use.
type SystemProxy struct {
	HTTP, HTTPS string   // "host:port", "" when unset
	Bypass      []string // patterns of hosts reached directly
	PAC         string   // an automatic configuration script, followed on Windows only
	Detect      bool     // the network says where such a script is (WPAD), Windows only
}

// EnvProxy is the first proxy variable set, "" when there is none.
func EnvProxy() string {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	return ""
}

// settingsFor is how long the system's settings and a script's answers are good
// for: a server outlives the network it started on.
const settingsFor = time.Minute

var settingsRead struct {
	sync.Mutex
	SystemProxy
	at time.Time
}

// ReadSystemProxy is the system settings.
func ReadSystemProxy() SystemProxy {
	settingsRead.Lock()
	defer settingsRead.Unlock()
	if time.Since(settingsRead.at) > settingsFor {
		settingsRead.SystemProxy, settingsRead.at = systemProxy(), time.Now()
	}
	return settingsRead.SystemProxy
}

// Proxy is the Proxy function of every HTTP client of the CLI: the environment
// wins, else the system settings.
func Proxy(req *http.Request) (*url.URL, error) {
	if EnvProxy() != "" {
		return http.ProxyFromEnvironment(req)
	}
	return systemProxyFor(ReadSystemProxy(), req.URL)
}

func systemProxyFor(p SystemProxy, target *url.URL) (*url.URL, error) {
	address := p.HTTP
	if target.Scheme == "https" {
		address = p.HTTPS
	}
	host := strings.ToLower(target.Hostname())
	ip := net.ParseIP(host)
	if host == "localhost" || ip != nil && ip.IsLoopback() {
		return nil, nil
	}
	// As Windows does, the other settings only count when the script is unusable.
	if p.PAC != "" || p.Detect {
		if picked, err := pacProxy(p, target); err == nil {
			return picked, nil
		}
	}
	if address == "" || bypassed(p.Bypass, host) {
		return nil, nil
	}
	return proxyURL(address)
}

func proxyURL(address string) (*url.URL, error) {
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	return url.Parse(address)
}

// ErrPACUnsupported is PACFailure off Windows.
var ErrPACUnsupported = errors.New("PAC scripts are only read on Windows")

// PACFailure is why the system's PAC script picks no proxy for target, nil when
// it does or when none is set.
func PACFailure(target *url.URL) error {
	p := ReadSystemProxy()
	if p.PAC == "" {
		return nil
	}
	_, err := pacProxy(p, target)
	return err
}

// AsksForProxyPassword reports that git, on its way to address, stopped to ask
// for a password for the proxy, not for the repository.
func AsksForProxyPassword(address string, err error) bool {
	target, bad := url.Parse(address)
	if bad != nil {
		return false
	}
	proxy, bad := Proxy(&http.Request{URL: target})
	if bad != nil || proxy == nil || !strings.Contains(err.Error(), "could not read ") {
		return false
	}
	return strings.Contains(err.Error(), "//"+proxy.Host+"'") || strings.Contains(err.Error(), "@"+proxy.Host+"'")
}

// proxyRefusal is a proxy's 407.
type proxyRefusal struct {
	proxy   *url.URL
	schemes []string
}

func (e *proxyRefusal) Error() string {
	text := "Proxy Authentication Required: "
	switch {
	case !wantsSignIn(e.schemes) || offers(e.schemes, "Basic"):
		return text + "the proxy asks for a password; put user and password into HTTPS_PROXY (`aghub-cli doctor --network` shows how)"
	case systemSignIn == nil:
		return text + "the proxy asks for NTLM or Kerberos sign-in, which aghub only supports on Windows"
	case e.proxy.User != nil:
		return text + "the proxy asks for NTLM or Kerberos sign-in; leave user and password out of HTTPS_PROXY to sign in as the logged-in user"
	}
	return text + "the proxy did not accept the logged-in user (NTLM or Kerberos)"
}

func offers(schemes []string, scheme string) bool {
	return slices.ContainsFunc(schemes, func(s string) bool { return strings.EqualFold(s, scheme) })
}

func wantsSignIn(schemes []string) bool {
	return offers(schemes, "NTLM") || offers(schemes, "Negotiate")
}

func challengeSchemes(h http.Header) []string {
	var out []string
	for _, value := range h.Values("Proxy-Authenticate") {
		scheme, _, _ := strings.Cut(value, " ")
		out = append(out, scheme)
	}
	return out
}

// proxied is a transport that gets through the proxies of company networks.
type proxied struct{ *http.Transport }

// signInAt holds the proxies known to want a sign-in, by host: asking them
// without one first would cost every request a round trip.
var signInAt sync.Map

// ThroughProxy makes t use Proxy, repeat a GET or HEAD once after a 407, which
// some proxies answer now and then, and sign in to a proxy that wants the
// logged-in user. t must not be used on its own any more.
func ThroughProxy(t *http.Transport) http.RoundTripper {
	t.Proxy = Proxy
	// net/http would reduce the answer to its reason phrase.
	t.OnProxyConnectResponse = func(_ context.Context, proxy *url.URL, _ *http.Request, res *http.Response) error {
		if res.StatusCode == http.StatusProxyAuthRequired {
			return &proxyRefusal{proxy, challengeSchemes(res.Header)}
		}
		return nil
	}
	return proxied{t}
}

func (t proxied) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := t.Proxy(req)
	if err != nil || proxy == nil || req.Body != nil || req.Method != http.MethodGet && req.Method != http.MethodHead {
		return t.Transport.RoundTrip(req)
	}
	if _, known := signInAt.Load(proxy.Host); known {
		return systemSignIn(req, proxy)
	}
	res, err := t.Transport.RoundTrip(req)
	var refusal *proxyRefusal
	switch {
	case errors.As(err, &refusal):
	case err == nil && res.StatusCode == http.StatusProxyAuthRequired: // http: no tunnel
		refusal = &proxyRefusal{proxy, challengeSchemes(res.Header)}
		res.Body.Close()
	default:
		return res, err
	}
	if systemSignIn != nil && proxy.User == nil && wantsSignIn(refusal.schemes) {
		signInAt.Store(proxy.Host, true)
		return systemSignIn(req, proxy)
	}
	return t.Transport.RoundTrip(req)
}

// bypassed matches the exception lists of both systems: "*" wildcards, Windows'
// "<local>" for names without a dot, and CIDR blocks such as 169.254/16.
func bypassed(patterns []string, host string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		pattern = strings.ToLower(strings.TrimSpace(pattern))
		if pattern == "<local>" {
			return !strings.Contains(host, ".")
		}
		if base, bits, ok := strings.Cut(pattern, "/"); ok {
			for strings.Count(base, ".") < 3 && !strings.Contains(base, ":") {
				base += ".0"
			}
			_, block, err := net.ParseCIDR(base + "/" + bits)
			ip := net.ParseIP(host)
			return err == nil && ip != nil && block.Contains(ip)
		}
		parts := strings.Split(pattern, "*")
		if len(parts) == 1 {
			return host == pattern || strings.HasPrefix(pattern, ".") && strings.HasSuffix(host, pattern)
		}
		if !strings.HasPrefix(host, parts[0]) {
			return false
		}
		rest := host[len(parts[0]):]
		for _, part := range parts[1 : len(parts)-1] {
			i := strings.Index(rest, part)
			if i < 0 {
				return false
			}
			rest = rest[i+len(part):]
		}
		return strings.HasSuffix(rest, parts[len(parts)-1])
	})
}

// parseScutil reads `scutil --proxy`.
func parseScutil(out string) SystemProxy {
	values := map[string]string{}
	var p SystemProxy
	exceptions := false
	lines := bufio.NewScanner(strings.NewReader(out))
	for lines.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(lines.Text()), " : ")
		switch {
		case key == "}":
			exceptions = false
		case !ok:
		case key == "ExceptionsList":
			exceptions = true
		case exceptions:
			p.Bypass = append(p.Bypass, value)
		default:
			values[key] = value
		}
	}
	for _, kind := range []struct {
		name string
		to   *string
	}{{"HTTP", &p.HTTP}, {"HTTPS", &p.HTTPS}} {
		if values[kind.name+"Enable"] == "1" && values[kind.name+"Proxy"] != "" {
			*kind.to = net.JoinHostPort(values[kind.name+"Proxy"], values[kind.name+"Port"])
		}
	}
	if values["ExcludeSimpleHostnames"] == "1" {
		p.Bypass = append(p.Bypass, "<local>")
	}
	if values["ProxyAutoConfigEnable"] == "1" {
		p.PAC = values["ProxyAutoConfigURLString"]
	}
	return p
}

// parseWinINET reads the values of the Internet Settings key. ProxyServer is
// "host:port" for everything or "http=h:p;https=h:p;…".
func parseWinINET(enabled bool, server, override, pac string) SystemProxy {
	p := SystemProxy{PAC: pac}
	if !enabled {
		return p
	}
	for _, part := range strings.Split(server, ";") {
		scheme, address, ok := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case !ok && scheme != "":
			p.HTTP, p.HTTPS = scheme, scheme
		case strings.EqualFold(scheme, "http"):
			p.HTTP = address
		case strings.EqualFold(scheme, "https"):
			p.HTTPS = address
		}
	}
	for _, pattern := range strings.Split(override, ";") {
		if pattern = strings.TrimSpace(pattern); pattern != "" {
			p.Bypass = append(p.Bypass, pattern)
		}
	}
	return p
}

// GitProxyEnv hands the system proxy to a git child when the environment names
// none. A proxy in git's own config still wins over these variables.
func GitProxyEnv() []string {
	if EnvProxy() != "" || os.Getenv("ALL_PROXY") != "" || os.Getenv("all_proxy") != "" {
		return nil
	}
	p := ReadSystemProxy()
	var env []string
	if p.HTTP != "" {
		env = append(env, "http_proxy=http://"+strings.TrimPrefix(p.HTTP, "http://"))
	}
	if p.HTTPS != "" {
		env = append(env, "HTTPS_PROXY=http://"+strings.TrimPrefix(p.HTTPS, "http://"))
	}
	if env != nil && len(p.Bypass) > 0 && os.Getenv("NO_PROXY") == "" && os.Getenv("no_proxy") == "" {
		var direct []string
		for _, pattern := range p.Bypass {
			if pattern != "<local>" {
				direct = append(direct, strings.TrimPrefix(pattern, "*"))
			}
		}
		env = append(env, "NO_PROXY="+strings.Join(direct, ","))
	}
	return env
}

// MaskProxy hides the password of a proxy address.
func MaskProxy(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		if i := strings.LastIndex(address, "@"); i >= 0 {
			return "***" + address[i:]
		}
		return address
	}
	if u.User != nil {
		if _, set := u.User.Password(); set {
			return strings.Replace(u.Redacted(), ":xxxxx@", ":***@", 1)
		}
	}
	return u.String()
}

// scutil is read with a deadline: nothing may hang on it.
func runScutil() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return ""
	}
	return string(out)
}
