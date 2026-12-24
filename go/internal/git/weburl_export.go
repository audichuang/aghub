package git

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
