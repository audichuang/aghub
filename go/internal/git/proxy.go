package git

// Go reads proxies from the environment only. Company machines usually set them
// in the system settings, so those apply when the environment names none. PAC
// files and NTLM are not supported; `doctor --network` says so.

import (
	"bufio"
	"context"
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
	PAC         string   // an automatic configuration script, which is not read
}

var readSystemProxy = sync.OnceValue(systemProxy)

// EnvProxy is the first proxy variable set, "" when there is none.
func EnvProxy() string {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	return ""
}

// ReadSystemProxy is the system settings, read once.
func ReadSystemProxy() SystemProxy { return readSystemProxy() }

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
	if address == "" || host == "localhost" || ip != nil && ip.IsLoopback() || bypassed(p.Bypass, host) {
		return nil, nil
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	return url.Parse(address)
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
