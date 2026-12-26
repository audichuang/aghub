package inference

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Store is the inventory under one app data directory. Every method opens its
// own connection, so nothing else pays for the database. A write holds the
// mutation lock over its keyring and row steps: another process may write back
// the whole row it read, or undo a key in a rollback.
type Store struct {
	Dir         string
	Credentials CredentialStore
	Warn        io.Writer // warnings and, if Verbose, the SQL trace; nil discards them
	Verbose     bool
}

const selectProvider = "SELECT id, latin_name, display_name, format, api_base_url, preset, masked_api_key FROM inference_providers"

const rustString = "alloc::string::String"

func decodeError(column, reason string) error {
	return fmt.Errorf("error occurred while decoding column %s: %s", column, reason)
}

// mismatched is the error for a value of a type sqlx does not convert. Only an
// outside writer can leave one: every column here has a type.
func mismatched(column, rustType, sqlType string, value any) error {
	actual := "BLOB"
	switch value.(type) {
	case string:
		actual = "TEXT"
	case int64:
		actual = "INTEGER"
	case float64:
		actual = "REAL"
	}
	return decodeError(column, "mismatched types; Rust type `"+rustType+"` (as SQL type `"+sqlType+"`) is not compatible with SQL type `"+actual+"`")
}

// decodeText reads a TEXT value as sqlx does: NULL is the empty string, but
// another type or invalid UTF-8 is refused rather than printed.
func decodeText(column, rustType string, value any) (string, error) {
	column = strconv.Quote(column)
	switch v := value.(type) {
	case nil:
		return "", nil
	case string:
		if !utf8.ValidString(v) {
			return "", dbError(decodeError(column, utf8Message(v)))
		}
		return v, nil
	}
	return "", dbError(mismatched(column, rustType, "TEXT", value))
}

// decodeOptional is decodeText for a column that may be NULL.
func decodeOptional(column string, value any) (*string, error) {
	if value == nil {
		return nil, nil
	}
	text, err := decodeText(column, "core::option::Option<"+rustString+">", value)
	if err != nil {
		return nil, err
	}
	return &text, nil
}

func decodeInt(column string, value any) (int64, error) {
	switch v := value.(type) {
	case nil:
		return 0, nil
	case int64:
		return v, nil
	}
	return 0, mismatched(column, "i64", "INTEGER", value)
}

func decodeBlob(column string, value any) ([]byte, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []byte:
		return v, nil
	case string:
		return []byte(v), nil
	}
	return nil, mismatched(column, "alloc::vec::Vec<u8>", "BLOB", value)
}

// utf8Message is Rust's Utf8Error for s, which is not valid UTF-8.
func utf8Message(s string) string {
	start := 0
	for {
		r, size := utf8.DecodeRuneInString(s[start:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		start += size
	}
	// The sequence is wrong at the first byte that makes it a "full rune".
	for n := 1; start+n <= len(s); n++ {
		if utf8.FullRuneInString(s[start : start+n]) {
			return fmt.Sprintf("invalid utf-8 sequence of %d bytes from index %d", max(n-1, 1), start)
		}
	}
	return fmt.Sprintf("incomplete utf-8 byte sequence from index %d", start)
}

// decodeProvider reads a selectProvider row in Rust's order, which decides the
// error reported: the format first, then the other columns as selected.
func decodeProvider(row []any) (p Provider, err error) {
	format, err := decodeText("format", rustString, row[3])
	if err != nil {
		return p, err
	}
	if p.Format, err = ParseFormat(format); err != nil {
		return p, err
	}
	for _, column := range []struct {
		name  string
		value any
		into  *string
	}{{"id", row[0], &p.ID}, {"latin_name", row[1], &p.LatinName}, {"display_name", row[2], &p.DisplayName}, {"api_base_url", row[4], &p.APIBaseURL}} {
		if *column.into, err = decodeText(column.name, rustString, column.value); err != nil {
			return p, err
		}
	}
	if p.Preset, err = decodeOptional("preset", row[5]); err != nil {
		return p, err
	}
	p.MaskedAPIKey, err = decodeText("masked_api_key", rustString, row[6])
	return p, err
}

// withModels decodes a provider and reads its models.
func withModels(c *conn, row []any) (Provider, error) {
	p, err := decodeProvider(row)
	if err != nil {
		return Provider{}, err
	}
	rows, err := c.query("SELECT name FROM inference_models WHERE provider_id = ? ORDER BY rowid", p.ID)
	if err != nil {
		return Provider{}, dbError(err)
	}
	p.Models = make([]string, len(rows))
	for i, row := range rows {
		if p.Models[i], err = decodeText("name", rustString, row[0]); err != nil {
			return Provider{}, err
		}
	}
	return p, nil
}

func fetch(c *conn, id string) (Provider, error) {
	row, err := c.first(selectProvider+" WHERE id = ?", id)
	if err != nil {
		return Provider{}, dbError(err)
	}
	if row == nil {
		return Provider{}, fmt.Errorf("provider not found: %s", id)
	}
	return withModels(c, row)
}

// List returns every provider in insertion order.
func (s Store) List() ([]Provider, error) {
	db, err := s.open()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.query(selectProvider + " ORDER BY rowid")
	if err != nil {
		return nil, dbError(err)
	}
	providers := make([]Provider, len(rows))
	for i, row := range rows {
		if providers[i], err = withModels(db, row); err != nil {
			return nil, err
		}
	}
	return providers, nil
}

// Get returns one provider.
func (s Store) Get(id string) (Provider, error) {
	db, err := s.open()
	if err != nil {
		return Provider{}, err
	}
	defer db.Close()
	return fetch(db, id)
}

// Missing is Get's "provider not found" when id is certainly not in the
// inventory, else nil, also when that cannot be told. It creates no database.
func (s Store) Missing(id string) error {
	absent := notFound(id)
	if _, err := os.Stat(paths.Join(s.Dir, FileName)); errors.Is(err, fs.ErrNotExist) {
		return absent
	}
	if _, err := s.Get(id); err != nil && err.Error() == absent.Error() {
		return absent
	}
	return nil
}

// checkUnique refuses a latin name another provider than ignoreID has.
func checkUnique(db *conn, latinName string, ignoreID *string) error {
	text, args := "SELECT COUNT(*) FROM inference_providers WHERE latin_name = ?", []any{latinName}
	if ignoreID != nil {
		text, args = text+" AND id != ?", append(args, *ignoreID)
	}
	row, err := db.first(text, args...)
	if err != nil {
		return dbError(err)
	}
	if row[0] != int64(0) {
		return fmt.Errorf("provider already exists: %s", latinName)
	}
	return nil
}

func replaceModels(db *conn, id string, models []string) error {
	if _, err := db.query("DELETE FROM inference_models WHERE provider_id = ?", id); err != nil {
		return dbError(err)
	}
	for _, name := range models {
		if _, err := db.query("INSERT INTO inference_models (provider_id, name) VALUES (?, ?)", id, name); err != nil {
			return dbError(err)
		}
	}
	return nil
}

func (s Store) warnRollback(step, id string, err error) {
	if err != nil && s.Warn != nil {
		fmt.Fprintf(s.Warn, "warning: inference provider %s: rollback step '%s' failed after a primary error; stored state may be inconsistent: %v\n", id, step, err)
	}
}

// Create validates, stores the key, then the row; a failed write undoes both.
func (s Store) Create(in Input) (Provider, error) {
	latinName, err := cleanLatinName(in.LatinName)
	if err != nil {
		return Provider{}, err
	}
	displayName, err := cleanDisplayName(in.DisplayName)
	if err != nil {
		return Provider{}, err
	}
	baseURL, err := cleanBaseURL(in.APIBaseURL)
	if err != nil {
		return Provider{}, err
	}
	models, err := cleanModelNames(in.Models)
	if err != nil {
		return Provider{}, err
	}
	if err := ensureAPIKey(in.APIKey); err != nil {
		return Provider{}, err
	}

	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return Provider{}, err
	}
	defer held.Release()
	db, err := s.open()
	if err != nil {
		return Provider{}, err
	}
	defer db.Close()
	if err := checkUnique(db, latinName, nil); err != nil {
		return Provider{}, err
	}
	p := Provider{
		ID: newID(), LatinName: latinName, DisplayName: displayName, Format: in.Format, APIBaseURL: baseURL,
		Preset: cleanPreset(in.Preset), MaskedAPIKey: maskAPIKey(in.APIKey), Models: models,
	}
	if err := s.Credentials.SetAPIKey(p.ID, in.APIKey); err != nil {
		return Provider{}, err
	}
	_, err = db.query("INSERT INTO inference_providers (id, latin_name, display_name, format, api_base_url, preset, masked_api_key) VALUES (?, ?, ?, ?, ?, ?, ?)",
		p.ID, p.LatinName, p.DisplayName, string(p.Format), p.APIBaseURL, p.Preset, p.MaskedAPIKey)
	if err != nil {
		err = dbError(err)
	} else {
		err = replaceModels(db, p.ID, p.Models)
	}
	if err != nil {
		s.warnRollback("delete_api_key", p.ID, s.Credentials.DeleteAPIKey(p.ID))
		if _, rollback := db.query("DELETE FROM inference_providers WHERE id = ?", p.ID); rollback != nil && s.Warn != nil {
			fmt.Fprintf(s.Warn, "warning: inference provider %s: rollback step 'delete_row' failed after a primary error; an orphan row may remain: %s\n", p.ID, sqlxMessage(rollback))
		}
		return Provider{}, err
	}
	return p, nil
}

// Update applies patch. The row and the model list are separate writes, as in
// Rust.
func (s Store) Update(id string, patch Patch) (Provider, error) {
	var models []string
	if patch.Models != nil {
		var err error
		if models, err = cleanModelNames(patch.Models); err != nil {
			return Provider{}, err
		}
	}

	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return Provider{}, err
	}
	defer held.Release()
	db, err := s.open()
	if err != nil {
		return Provider{}, err
	}
	defer db.Close()
	p, err := fetch(db, id)
	if err != nil {
		return Provider{}, err
	}
	if patch.LatinName != nil {
		name, err := cleanLatinName(*patch.LatinName)
		if err != nil {
			return Provider{}, err
		}
		if err := checkUnique(db, name, &id); err != nil {
			return Provider{}, err
		}
		p.LatinName = name
	}
	if patch.DisplayName != nil {
		if p.DisplayName, err = cleanDisplayName(*patch.DisplayName); err != nil {
			return Provider{}, err
		}
	}
	if patch.Format != nil {
		p.Format = *patch.Format
	}
	if patch.APIBaseURL != nil {
		if p.APIBaseURL, err = cleanBaseURL(*patch.APIBaseURL); err != nil {
			return Provider{}, err
		}
	}
	if patch.Preset != nil {
		p.Preset = cleanPreset(*patch.Preset)
	}
	if models != nil {
		p.Models = models
	}

	var previous string
	var hadPrevious bool
	if patch.APIKey != nil {
		if err := ensureAPIKey(*patch.APIKey); err != nil {
			return Provider{}, err
		}
		if previous, hadPrevious, err = s.Credentials.APIKey(id); err != nil {
			return Provider{}, err
		}
		if err := s.Credentials.SetAPIKey(id, *patch.APIKey); err != nil {
			return Provider{}, err
		}
		p.MaskedAPIKey = maskAPIKey(*patch.APIKey)
	}

	_, err = db.query("UPDATE inference_providers SET latin_name = ?, display_name = ?, format = ?, api_base_url = ?, preset = ?, masked_api_key = ? WHERE id = ?",
		p.LatinName, p.DisplayName, string(p.Format), p.APIBaseURL, p.Preset, p.MaskedAPIKey, id)
	if err != nil {
		err = dbError(err)
	} else if models != nil {
		err = replaceModels(db, id, p.Models)
	}
	if err != nil {
		if patch.APIKey != nil {
			s.restoreKey(id, previous, hadPrevious)
		}
		return Provider{}, err
	}
	return p, nil
}

func (s Store) restoreKey(id, previous string, had bool) {
	if had {
		s.warnRollback("restore_api_key", id, s.Credentials.SetAPIKey(id, previous))
	} else {
		s.warnRollback("delete_api_key", id, s.Credentials.DeleteAPIKey(id))
	}
}

// Delete removes the row and its key. It does NOT touch agent configs that
// refer to the provider; the caller has to remove those first.
func (s Store) Delete(id string) (Provider, error) {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return Provider{}, err
	}
	defer held.Release()
	db, err := s.open()
	if err != nil {
		return Provider{}, err
	}
	defer db.Close()
	p, err := fetch(db, id)
	if err != nil {
		return Provider{}, err
	}
	// Read under the lock: the only value a rollback may restore. A failed
	// read stops here, rather than silently disabling the rollback.
	key, had, err := s.Credentials.APIKey(id)
	if err != nil {
		return Provider{}, err
	}
	if err := s.Credentials.DeleteAPIKey(id); err != nil {
		return Provider{}, err
	}
	if _, err := db.query("DELETE FROM inference_providers WHERE id = ?", id); err != nil {
		if had {
			s.restoreKey(id, key, true)
		}
		return Provider{}, dbError(err)
	}
	return p, nil
}

// APIKey reads the key of an existing provider.
func (s Store) APIKey(id string) (string, bool, error) {
	if _, err := s.Get(id); err != nil {
		return "", false, err
	}
	return s.Credentials.APIKey(id)
}

// SetAPIKey replaces the key of an existing provider and its masked preview.
func (s Store) SetAPIKey(id, key string) error {
	if err := ensureAPIKey(key); err != nil {
		return err
	}
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return err
	}
	defer held.Release()
	db, err := s.open()
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := fetch(db, id); err != nil {
		return err
	}
	previous, had, err := s.Credentials.APIKey(id)
	if err != nil {
		return err
	}
	if err := s.Credentials.SetAPIKey(id, key); err != nil {
		return err
	}
	if _, err := db.query("UPDATE inference_providers SET masked_api_key = ? WHERE id = ?", maskAPIKey(key), id); err != nil {
		s.restoreKey(id, previous, had)
		return dbError(err)
	}
	return nil
}

// DeleteAPIKey removes the key of an existing provider and keeps the provider.
func (s Store) DeleteAPIKey(id string) error {
	held, err := lock.AcquireConfig(writeOp, "")
	if err != nil {
		return err
	}
	defer held.Release()
	db, err := s.open()
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := fetch(db, id); err != nil {
		return err
	}
	previous, had, err := s.Credentials.APIKey(id)
	if err != nil {
		return err
	}
	if err := s.Credentials.DeleteAPIKey(id); err != nil {
		return err
	}
	if _, err := db.query("UPDATE inference_providers SET masked_api_key = '' WHERE id = ?", id); err != nil {
		if had {
			s.restoreKey(id, previous, true)
		}
		return dbError(err)
	}
	return nil
}

func newID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func cleanModelNames(models []string) ([]string, error) {
	seen := map[string]bool{}
	clean := make([]string, 0, len(models))
	for _, name := range models {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, errors.New("model name cannot be empty")
		}
		folded := []byte(name)
		for i, c := range folded {
			if 'A' <= c && c <= 'Z' {
				folded[i] = c + 'a' - 'A'
			}
		}
		if seen[string(folded)] {
			return nil, fmt.Errorf("inference model already exists: %s", name)
		}
		seen[string(folded)] = true
		clean = append(clean, name)
	}
	return clean, nil
}

func cleanPreset(preset string) *string {
	if preset = strings.TrimSpace(preset); preset == "" {
		return nil
	}
	return &preset
}

func cleanLatinName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("provider latin name cannot be empty")
	}
	for _, c := range []byte(name) {
		if c < 'a' || c > 'z' {
			return "", fmt.Errorf("provider latin name must contain only lowercase a-z: %s", name)
		}
	}
	return name, nil
}

// The display name shares the latin name's message.
func cleanDisplayName(name string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		return "", errors.New("provider latin name cannot be empty")
	}
	return name, nil
}

func cleanBaseURL(url string) (string, error) {
	if url = strings.TrimSpace(url); url == "" {
		return "", errors.New("provider API base URL cannot be empty")
	}
	return url, nil
}

func ensureAPIKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("provider API key cannot be empty")
	}
	return nil
}

func maskAPIKey(key string) string {
	chars := []rune(strings.TrimSpace(key))
	n := len(chars)
	if n <= 4 {
		return strings.Repeat("*", n)
	}
	visible := min(max(n/6, 1), 6)
	return string(chars[:visible]) + strings.Repeat("*", n-2*visible) + string(chars[n-visible:])
}
