package git

// WebURL are the parts of a URL as Rust's url::Url reads it. Port is the
// explicit or the scheme's default one, "" when it has neither.
type WebURL struct {
	Scheme, Username, Password, Host, Port string
}

// ParseWebURL reads raw, false when it is not an absolute URL.
func ParseWebURL(raw string) (WebURL, bool) {
	u, err := parseWebURL(raw)
	if err != nil {
		return WebURL{}, false
	}
	port := u.port
	if port == "" {
		port = defaultPorts[u.scheme]
	}
	return WebURL{u.scheme, u.username, u.password, u.host, port}, true
}

// SerializeWebURL is Rust's url::Url::parse(raw).to_string(), with rootPath as
// the path of a URL that only has "/" and no query or fragment.
func SerializeWebURL(raw, rootPath string) (string, error) {
	u, err := parseWebURL(raw)
	if err != nil {
		return "", err
	}
	if u.path == "/" && !u.hasQuery && !u.hasFragment {
		u.path = rootPath
	}
	return u.String(), nil
}
