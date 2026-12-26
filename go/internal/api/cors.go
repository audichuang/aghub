package api

import (
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The CORS policy of crates/api/src/lib.rs, as rocket_cors applies it: a
// disallowed origin is refused outright, not merely left without the headers.
var (
	allowedTupleOrigins = []string{"http://localhost:1420", "http://tauri.localhost", "https://tauri.localhost"}
	allowedOpaqueOrigin = "tauri://localhost"
	allowedMethods      = []string{"OPTIONS", "GET", "POST", "PUT", "DELETE"}
	allowedHeaders      = []string{"Authorization", "Accept", "Content-Type", gitTokensHeader}
	knownMethods        = append([]string{"HEAD", "TRACE", "CONNECT", "PATCH"}, allowedMethods...)
)

var defaultPorts = map[string]uint64{"http": 80, "https": 443, "ws": 80, "wss": 443, "ftp": 21}

// parseOrigin reads an Origin header as the url crate does: echo is what the
// answer repeats, ok is false when it is not a URL at all.
func parseOrigin(s string) (echo string, allowed, ok bool) {
	if strings.EqualFold(s, "null") {
		return "null", false, true
	}
	scheme, rest, found := strings.Cut(s, ":")
	if !found || !isScheme(scheme) {
		return "", false, false
	}
	scheme = strings.ToLower(scheme)
	standard, special := defaultPorts[scheme]
	if !special {
		return s, s == allowedOpaqueOrigin, true
	}
	authority := strings.TrimLeft(rest, `/\`)
	if i := strings.IndexAny(authority, `/\?#`); i >= 0 {
		authority = authority[:i]
	}
	authority = authority[strings.LastIndexByte(authority, '@')+1:]
	host, port, _ := strings.Cut(authority, ":")
	if strings.HasPrefix(authority, "[") {
		inner, tail, closed := strings.Cut(authority[1:], "]")
		if !closed || net.ParseIP(inner) == nil || tail != "" && tail[0] != ':' {
			return "", false, false
		}
		host, port = "["+inner+"]", strings.TrimPrefix(tail, ":")
	} else {
		// The url crate decodes the host before it judges it.
		host = unescape(host)
		if host == "" || !utf8.ValidString(host) || strings.ContainsFunc(host, forbiddenInHost) || badIPv4(host) {
			return "", false, false
		}
	}
	echo = scheme + "://" + strings.ToLower(host)
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return "", false, false
		}
		if n != standard {
			echo += ":" + strconv.FormatUint(n, 10)
		}
	}
	return echo, slices.Contains(allowedTupleOrigins, echo), true
}

func forbiddenInHost(c rune) bool {
	return c <= ' ' || c == 0x7f || strings.ContainsRune(`#/:<>?@[\]^|%`, c)
}

// badIPv4: a host whose last label is a number is an IPv4 address to the url
// crate, which refuses one that does not fit.
func badIPv4(host string) bool {
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	number := func(s string) (uint64, bool) {
		base := 10
		if hex, ok := strings.CutPrefix(strings.ToLower(s), "0x"); ok {
			if hex == "" {
				return 0, true
			}
			s, base = hex, 16
		} else if len(s) > 1 && s[0] == '0' {
			s, base = s[1:], 8
		}
		n, err := strconv.ParseUint(s, base, 64)
		return n, err == nil
	}
	last := labels[len(labels)-1]
	if _, ok := number(last); !ok && (last == "" || strings.Trim(last, "0123456789") != "") {
		return false
	}
	if len(labels) > 4 {
		return true
	}
	for i, label := range labels {
		n, ok := number(label)
		limit := uint64(256)
		if i == len(labels)-1 {
			limit = 1 << (8 * (5 - len(labels)))
		}
		if !ok || n >= limit {
			return true
		}
	}
	return false
}

func isScheme(s string) bool {
	for i, c := range []byte(s) {
		letter := c|0x20 >= 'a' && c|0x20 <= 'z'
		if !letter && (i == 0 || !strings.ContainsRune("0123456789+-.", rune(c))) {
			return false
		}
	}
	return s != ""
}

// cors applies the policy and reports whether the request goes on to a route.
// Preflights end here: no route serves OPTIONS.
func (s *server) cors(w http.ResponseWriter, r *http.Request) bool {
	preflight := r.Method == http.MethodOptions
	origins := r.Header.Values("Origin")
	_, inAPI := underAPI(segments(r))
	if len(origins) == 0 {
		if preflight && inAPI {
			w.WriteHeader(http.StatusNoContent)
			return false
		}
		return true
	}
	echo, allowed, ok := parseOrigin(origins[0])
	if !ok {
		// Rocket ends this one with the 400 body and a 500 status.
		writeJSON(w, http.StatusInternalServerError, statusReply(http.StatusBadRequest))
		return false
	}
	var method, headers []string
	if preflight {
		method = r.Header.Values("Access-Control-Request-Method")
		if len(method) > 0 && !slices.ContainsFunc(knownMethods, equalFold(method[0])) {
			writeStatus(w, http.StatusBadRequest)
			return false
		}
		if list := r.Header.Get("Access-Control-Request-Headers"); strings.TrimSpace(list) != "" {
			for _, name := range strings.Split(list, ",") {
				name = strings.TrimSpace(name)
				if !slices.ContainsFunc(headers, equalFold(name)) {
					headers = append(headers, name)
				}
			}
		}
	}
	switch {
	case !allowed:
		writeStatus(w, http.StatusForbidden)
		return false
	case preflight && len(method) == 0:
		writeStatus(w, http.StatusBadRequest)
		return false
	case preflight && !slices.ContainsFunc(allowedMethods, equalFold(method[0])),
		slices.ContainsFunc(headers, func(h string) bool { return !slices.ContainsFunc(allowedHeaders, equalFold(h)) }):
		writeStatus(w, http.StatusForbidden)
		return false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", echo)
	h.Set("Access-Control-Allow-Credentials", "true")
	if !preflight {
		return true
	}
	if len(headers) > 0 {
		h.Set("Access-Control-Allow-Headers", strings.Join(headers, ", "))
	}
	h.Set("Access-Control-Allow-Methods", strings.Join(allowedMethods, ", "))
	if !inAPI {
		h.Set("Content-Type", "application/json") // left over from the 404
	}
	w.WriteHeader(http.StatusNoContent)
	return false
}

func equalFold(want string) func(string) bool {
	return func(s string) bool { return strings.EqualFold(s, want) }
}

// trustedCaller guards the local API against pages of other origins and DNS
// rebinding, without a shared token. An absent header passes, so non-browser
// clients work.
func trustedCaller(r *http.Request) bool {
	if origin := r.Header.Values("Origin"); len(origin) > 0 && !trustedOrigin(origin[0]) {
		return false
	}
	// Go moves Host here; HTTP/1.1 requires it, so "" there means sent empty.
	if r.Host == "" {
		return !r.ProtoAtLeast(1, 1)
	}
	return trustedHost(r.Host)
}

func trustedOrigin(origin string) bool {
	scheme, rest, found := strings.Cut(strings.TrimSpace(origin), "://")
	if !found {
		return false
	}
	authority, _, _ := strings.Cut(rest, "/")
	switch strings.ToLower(scheme) {
	case "http", "https", "tauri":
		return trustedHost(authority)
	}
	return false
}

// trustedHost checks the host of "host", "host:port" or "[::1]:port".
func trustedHost(authority string) bool {
	authority = strings.TrimSpace(authority)
	host, _, _ := strings.Cut(authority, ":")
	if rest, ok := strings.CutPrefix(authority, "["); ok {
		var closed bool
		if host, _, closed = strings.Cut(rest, "]"); !closed {
			return false
		}
	}
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1", "tauri.localhost":
		return true
	}
	return false
}
