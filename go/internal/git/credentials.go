package git

import "os"

// Environment variable names for git credentials.
const (
	UsernameEnv = "GIT_USERNAME"
	PasswordEnv = "GIT_PASSWORD"
)

// Credentials for git authentication.
type Credentials struct {
	Username, Password string
}

// ReadCredentials reads GIT_USERNAME / GIT_PASSWORD; nil if either is empty.
func ReadCredentials() *Credentials {
	username, password := os.Getenv(UsernameEnv), os.Getenv(PasswordEnv)
	if username == "" || password == "" {
		return nil
	}
	return &Credentials{Username: username, Password: password}
}

// InjectCredentials returns url with the credentials as userinfo. HTTPS only.
// The result holds the secret: it must never reach argv, a log or an error.
func InjectCredentials(url string, creds Credentials) (string, error) {
	u, err := parseWebURL(url)
	if err != nil {
		return "", &Error{Kind: KindURLParse, Msg: err.Error()}
	}
	if u.scheme != "https" {
		return "", notHTTPS(url)
	}
	u.username = percentEncode(creds.Username, setUserinfo)
	u.password = percentEncode(creds.Password, setUserinfo)
	return u.String(), nil
}
