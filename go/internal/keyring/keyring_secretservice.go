//go:build !darwin && !windows

package keyring

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"os"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"

	"github.com/audichuang/aghub/go/internal/model"
)

// The Secret Service API as zbus-secret-service-keyring-store uses it: items
// found by the "service" and "username" attributes, secrets sent over a
// DH-encrypted session, new items in the default collection.

const (
	busName     = "org.freedesktop.secrets"
	servicePath = dbus.ObjectPath("/org/freedesktop/secrets")
	ifService   = "org.freedesktop.Secret.Service"
	ifCollect   = "org.freedesktop.Secret.Collection"
	ifItem      = "org.freedesktop.Secret.Item"
	ifPrompt    = "org.freedesktop.Secret.Prompt"
	algorithm   = "dh-ietf1024-sha256-aes128-cbc-pkcs7"
)

// The second Oakley group (RFC 2409), generator 2.
var prime, _ = new(big.Int).SetString("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74"+
	"020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9"+
	"A637ED6B0BFF5CB6F406B7EDEE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381FFFFFFFFFFFFFFFF", 16)

type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

type secretService struct {
	conn    *dbus.Conn
	session dbus.ObjectPath
	key     []byte
}

// busAddress is zbus's session bus address. A variable set to "" is used, and
// refused, rather than defaulted.
func busAddress() string {
	if address, ok := os.LookupEnv("DBUS_SESSION_BUS_ADDRESS"); ok && utf8.ValidString(address) {
		return address
	}
	dir, ok := os.LookupEnv("XDG_RUNTIME_DIR")
	if !ok || !utf8.ValidString(dir) {
		dir = fmt.Sprintf("/run/user/%d", os.Geteuid())
	}
	return "unix:path=" + dir + "/bus"
}

// parseAddress splits "transport:key=value,..." as zbus does.
func parseAddress(address string) (transport string, options map[string]string, ok bool) {
	transport, rest, ok := strings.Cut(address, ":")
	if !ok || transport == "" {
		return "", nil, false
	}
	options = map[string]string{}
	if rest == "" {
		return transport, options, true
	}
	for _, pair := range strings.Split(rest, ",") {
		key, value, found := strings.Cut(pair, "=")
		notAlnum := func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsLetter(r) && !unicode.IsDigit(r) }
		if !found || key == "" || value == "" || strings.ContainsFunc(key, notAlnum) {
			return "", nil, false
		}
		options[key] = value
	}
	return transport, options, true
}

const noProvider = "no secret service provider or dbus session found"

// dial connects as zbus does, with its error texts. godbus would split the
// address on ";" and unescape a path that zbus takes as it stands.
func dial(address string) (*dbus.Conn, error) {
	transport, options, ok := parseAddress(address)
	if !ok {
		return nil, platformFailure(noProvider)
	}
	if guid, ok := options["guid"]; ok && (len(guid) != 32 || strings.Trim(guid, "0123456789abcdefABCDEF") != "") {
		return nil, platformFailure("zbus error: Invalid GUID")
	}
	switch transport {
	case "unix":
	case "tcp", "nonce-tcp":
		conn, err := dbus.Dial(address)
		if err != nil {
			return nil, failed(err)
		}
		return conn, nil
	default: // shortcut: unixexec and ibus, which zbus speaks, are no session bus anyone runs
		return nil, platformFailure(noProvider)
	}
	var kinds []string
	for _, kind := range []string{"path", "abstract", "dir", "tmpdir"} {
		if _, ok := options[kind]; ok {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) != 1 {
		return nil, platformFailure(noProvider)
	}
	if kinds[0] == "dir" || kinds[0] == "tmpdir" { // only a server can use these
		return nil, platformFailure("zbus error: Connection support is lacking")
	}
	// Rust's std refuses a path that does not fit sockaddr_un before connecting.
	if kinds[0] == "path" && len(options["path"]) >= len(syscall.RawSockaddrUnix{}.Path) {
		return nil, platformFailure("zbus error: I/O error: path must be shorter than SUN_LEN")
	}
	escaped := "unix:" + kinds[0] + "=" + dbus.EscapeBusAddressValue(options[kinds[0]])
	conn, err := dbus.Dial(escaped)
	if err != nil {
		if guid, ok := options["guid"]; ok {
			escaped += ",guid=" + guid
		}
		return nil, platformFailure("zbus error: Failed to connect to address `" + escaped + "`: " + model.IOMessage(err))
	}
	return conn, nil
}

func cause(err error) string {
	var remote dbus.Error
	if errors.As(err, &remote) {
		if len(remote.Body) > 0 {
			return fmt.Sprintf("zbus error: %s: %v", remote.Name, remote.Body[0])
		}
		return "zbus error: " + remote.Name
	}
	return "zbus error: I/O error: " + model.IOMessage(err)
}

func failed(err error) error { return platformFailure(cause(err)) }

// Open connects and negotiates the encrypted session.
func Open() (Keyring, error) {
	conn, err := dial(busAddress())
	if err != nil {
		return nil, err
	}
	s := &secretService{conn: conn}
	if err := s.negotiate(); err != nil {
		conn.Close()
		return nil, failed(err)
	}
	return s, nil
}

func (s *secretService) negotiate() error {
	if err := s.conn.Auth(nil); err != nil {
		return err
	}
	if err := s.conn.Hello(); err != nil {
		return err
	}
	random := make([]byte, 128)
	rand.Read(random) // never fails
	private := new(big.Int).SetBytes(random)
	public := new(big.Int).Exp(big.NewInt(2), private, prime)

	var output dbus.Variant
	if err := s.call(servicePath, ifService+".OpenSession", algorithm, dbus.MakeVariant(public.Bytes())).Store(&output, &s.session); err != nil {
		return err
	}
	server, ok := output.Value().([]byte)
	if !ok {
		return errors.New("unexpected session output")
	}
	shared := new(big.Int).Exp(new(big.Int).SetBytes(server), private, prime)
	var err error
	s.key, err = hkdf.Key(sha256.New, shared.FillBytes(make([]byte, 128)), nil, "", 16)
	return err
}

func (s *secretService) call(path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	return s.conn.Object(busName, path).Call(method, 0, args...)
}

func (s *secretService) Close() { s.conn.Close() }

// prompt runs a service prompt and waits for the user.
func (s *secretService) prompt(path dbus.ObjectPath) error {
	signals := make(chan *dbus.Signal, 8)
	if err := s.conn.AddMatchSignal(dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(ifPrompt), dbus.WithMatchMember("Completed")); err != nil {
		return failed(err)
	}
	s.conn.Signal(signals)
	defer s.conn.RemoveSignal(signals)
	if err := s.call(path, ifPrompt+".Prompt", "").Err; err != nil {
		return failed(err)
	}
	for signal := range signals {
		if signal.Path != path || signal.Name != ifPrompt+".Completed" || len(signal.Body) == 0 {
			continue
		}
		if dismissed, _ := signal.Body[0].(bool); dismissed {
			return noAccess("SS error: prompt dismissed")
		}
		return nil
	}
	return platformFailure("SS error: connection closed before prompt completed")
}

func (s *secretService) unlock(objects []dbus.ObjectPath) error {
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := s.call(servicePath, ifService+".Unlock", objects).Store(&unlocked, &prompt); err != nil {
		return failed(err)
	}
	if len(unlocked) == 0 {
		return s.prompt(prompt)
	}
	return nil
}

func attributes(service, user string) map[string]string {
	return map[string]string{"service": service, "username": user}
}

// find is the one matching item, unlocked.
func (s *secretService) find(service, user string) (dbus.ObjectPath, error) {
	var unlocked, locked []dbus.ObjectPath
	if err := s.call(servicePath, ifService+".SearchItems", attributes(service, user)).Store(&unlocked, &locked); err != nil {
		return "", failed(err)
	}
	if len(locked) > 0 {
		if err := s.unlock(locked); err != nil {
			return "", err
		}
	}
	switch items := slices.Concat(unlocked, locked); len(items) {
	case 0:
		return "", ErrNotFound
	case 1:
		return items[0], nil
	default:
		return "", &Error{false, fmt.Sprintf("Entry is matched by %d credentials", len(items))}
	}
}

func (s *secretService) Get(service, user string) (string, error) {
	item, err := s.find(service, user)
	if err != nil {
		return "", err
	}
	var secret dbusSecret
	if err := s.call(item, ifItem+".GetSecret", s.session).Store(&secret); err != nil {
		return "", failed(err)
	}
	plain, err := s.decrypt(secret)
	if err != nil {
		return "", platformFailure("Crypto error: " + err.Error())
	}
	return text(plain)
}

func (s *secretService) encrypt(plain []byte) (dbusSecret, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return dbusSecret{}, err
	}
	iv := make([]byte, aes.BlockSize)
	rand.Read(iv)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	value := slices.Clone(plain)
	for range pad {
		value = append(value, byte(pad))
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(value, value)
	return dbusSecret{s.session, iv, value, "application/octet-stream"}, nil
}

func (s *secretService) decrypt(secret dbusSecret) ([]byte, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	n := len(secret.Value)
	if n == 0 || n%aes.BlockSize != 0 || len(secret.Parameters) != aes.BlockSize {
		return nil, errors.New("message decryption failed")
	}
	plain := make([]byte, n)
	cipher.NewCBCDecrypter(block, secret.Parameters).CryptBlocks(plain, secret.Value)
	pad := int(plain[n-1])
	if pad == 0 || pad > aes.BlockSize {
		return nil, errors.New("message decryption failed")
	}
	return plain[:n-pad], nil
}

func (s *secretService) Set(service, user, secret string) error {
	sealed, err := s.encrypt([]byte(secret))
	if err != nil {
		return platformFailure("Crypto error: " + err.Error())
	}
	item, err := s.find(service, user)
	switch {
	case err == nil:
		if err := s.call(item, ifItem+".SetSecret", sealed).Err; err != nil {
			return failed(err)
		}
		return nil
	case !errors.Is(err, ErrNotFound):
		return err
	}

	var collection dbus.ObjectPath
	if err := s.call(servicePath, ifService+".ReadAlias", "default").Store(&collection); err != nil {
		return failed(err)
	}
	if collection == "/" {
		return noAccess("SS error: result not returned from SS API")
	}
	locked, err := s.conn.Object(busName, collection).GetProperty(ifCollect + ".Locked")
	if err != nil {
		return failed(err)
	}
	if isLocked, _ := locked.Value().(bool); isLocked {
		if err := s.unlock([]dbus.ObjectPath{collection}); err != nil {
			return err
		}
	}
	properties := map[string]dbus.Variant{
		ifItem + ".Label":      dbus.MakeVariant("keyring:" + user + "@" + service),
		ifItem + ".Attributes": dbus.MakeVariant(attributes(service, user)),
	}
	var created, prompt dbus.ObjectPath
	if err := s.call(collection, ifCollect+".CreateItem", properties, sealed, true).Store(&created, &prompt); err != nil {
		return failed(err)
	}
	if created == "/" {
		return s.prompt(prompt)
	}
	return nil
}

func (s *secretService) Delete(service, user string) error {
	item, err := s.find(service, user)
	if err != nil {
		return err
	}
	var prompt dbus.ObjectPath
	if err := s.call(item, ifItem+".Delete").Store(&prompt); err != nil {
		return failed(err)
	}
	if prompt != "/" {
		return s.prompt(prompt)
	}
	return nil
}

func DebugStore() string {
	return fmt.Sprintf("Store { vendor: %q, id: %q }",
		"Secret Service store, https://crates.io/crates/zbus-secret-service-keyring-store", instantiated("1.0.1"))
}

func DebugEntry(service, user string) string {
	return fmt.Sprintf("Specifier { label: %q, target: None, service: %q, user: %q }", "keyring:"+user+"@"+service, service, user)
}
