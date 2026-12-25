package inference

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/audichuang/aghub/go/internal/keyring"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// CredentialStore keeps API keys outside the database.
type CredentialStore interface {
	APIKey(id string) (key string, found bool, err error)
	SetAPIKey(id, key string) error
	DeleteAPIKey(id string) error
}

const keyringService = "aghub.inference_provider"

func keyringUser(id string) string { return "provider:" + id + ":api_key" }

// NativeCredentials is the OS keyring, with the Rust build's item layout.
type NativeCredentials struct {
	Warn    io.Writer // ignored delete errors and, if Verbose, each step; nil discards them
	Verbose bool
	Keyring func() (keyring.Keyring, error) // nil = keyring.Open
	stored  sync.Once
}

// debug prints what keyring-core logs. No secret reaches it.
func (c *NativeCredentials) debug(line ...string) {
	if c.Verbose && c.Warn != nil {
		fmt.Fprintln(c.Warn, "# "+strings.Join(line, ""))
	}
}

// open returns the keyring and the description of the provider's entry.
func (c *NativeCredentials) open(id string) (keyring.Keyring, string, error) {
	c.debug("getting the default credential store")
	open := c.Keyring
	if open == nil {
		open = keyring.Open
	}
	ring, err := open()
	if err != nil {
		return nil, "", keyringError(err)
	}
	c.stored.Do(func() { c.debug("setting the default credential store to ", keyring.DebugStore()) })
	entry := keyring.DebugEntry(keyringService, keyringUser(id))
	c.debug("creating entry with service ", keyringService, ", user ", keyringUser(id))
	c.debug("create entry wrapping ", entry)
	c.debug("created entry ", entry)
	return ring, entry, nil
}

func keyringError(err error) error {
	var failure *keyring.Error
	if errors.As(err, &failure) && failure.Unavailable {
		return errors.New("credential backend unavailable: " + err.Error())
	}
	return errors.New("keyring error: " + err.Error())
}

func (c *NativeCredentials) APIKey(id string) (string, bool, error) {
	ring, entry, err := c.open(id)
	if err != nil {
		return "", false, err
	}
	defer ring.Close()
	c.debug("get password from entry ", entry)
	key, err := ring.Get(keyringService, keyringUser(id))
	switch {
	case errors.Is(err, keyring.ErrNotFound):
		return "", false, nil
	case err != nil:
		return "", false, keyringError(err)
	}
	return key, true, nil
}

func (c *NativeCredentials) SetAPIKey(id, key string) error {
	ring, entry, err := c.open(id)
	if err != nil {
		return err
	}
	defer ring.Close()
	c.debug("set password for entry ", entry)
	if err := ring.Set(keyringService, keyringUser(id), key); err != nil {
		return keyringError(err)
	}
	return nil
}

// DeleteAPIKey is best effort: removing a provider must succeed even if its key
// is absent or cannot be removed.
func (c *NativeCredentials) DeleteAPIKey(id string) error {
	ring, entry, err := c.open(id)
	if err != nil {
		return err
	}
	defer ring.Close()
	c.debug("delete entry ", entry)
	err = ring.Delete(keyringService, keyringUser(id))
	if err != nil && !errors.Is(err, keyring.ErrNotFound) && c.Warn != nil {
		fmt.Fprintf(c.Warn, "warning: ignoring keyring delete error for provider %s: %v\n", id, err)
	}
	return nil
}

// FileCredentials is a PLAINTEXT JSON file, for tests only: the shipped binary
// never selects it.
type FileCredentials struct{ Path string }

func (c FileCredentials) load() (map[string]string, error) {
	data, err := os.ReadFile(c.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("IO error: %s", model.IOMessage(err))
	}
	// null, for the file or for a key, is corrupt and not an empty value.
	var stored map[string]*string
	err = json.Unmarshal(data, &stored)
	if err == nil && stored == nil {
		err = errors.New("invalid type: null, expected a map")
	}
	keys := map[string]string{}
	for id, key := range stored {
		if key == nil {
			err = errors.New("invalid type: null, expected a string")
			break
		}
		keys[id] = *key
	}
	if err != nil {
		return nil, fmt.Errorf("keyring error: corrupt credential file %s: %v", c.Path, err)
	}
	return keys, nil
}

func (c FileCredentials) store(keys map[string]string) error {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false) // as serde_json writes it
	if err := encoder.Encode(keys); err != nil {
		return keyringError(err)
	}
	data := bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))
	// Temp file plus rename: a crash never truncates the existing keys.
	temp := strings.TrimSuffix(c.Path, filepath.Ext(c.Path)) + ".tmp"
	err := lock.MkdirAll(filepath.Dir(c.Path))
	if err == nil {
		err = os.WriteFile(temp, data, 0o600)
	}
	if err == nil {
		err = os.Rename(temp, c.Path)
	}
	if err != nil {
		return fmt.Errorf("IO error: %s", model.IOMessage(err))
	}
	return nil
}

func (c FileCredentials) APIKey(id string) (string, bool, error) {
	keys, err := c.load()
	key, found := keys[id]
	return key, found, err
}

func (c FileCredentials) SetAPIKey(id, key string) error {
	keys, err := c.load()
	if err != nil {
		return err
	}
	keys[id] = key
	return c.store(keys)
}

func (c FileCredentials) DeleteAPIKey(id string) error {
	keys, err := c.load()
	if err != nil {
		return err
	}
	delete(keys, id)
	return c.store(keys)
}
