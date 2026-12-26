package remote

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Host is an alias of the user's ssh configuration.
type Host struct {
	Alias    string `json:"alias"`
	HostName string `json:"hostName,omitzero"`
}

// Hosts are the aliases in ~/.ssh/config and what it includes, none without one.
func Hosts() ([]Host, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	r := hostReader{home: home, dir: filepath.Join(home, ".ssh"), seen: map[string]bool{}, read: map[string]bool{}}
	err = r.file(filepath.Join(r.dir, "config"))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return r.hosts, err
}

type hostReader struct {
	home, dir  string
	hosts      []Host
	seen, read map[string]bool // aliases, files
}

func (r *hostReader) file(name string) error {
	real, err := filepath.EvalSymlinks(name)
	if err != nil || r.read[real] {
		return err
	}
	r.read[real] = true
	text, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	var aliases []string
	hostName := ""
	flush := func() {
		for _, alias := range aliases {
			if !r.seen[alias] {
				r.seen[alias] = true
				r.hosts = append(r.hosts, Host{Alias: alias, HostName: hostName})
			}
		}
		aliases, hostName = nil, ""
	}
	for line := range strings.Lines(string(text)) {
		line, _, _ = strings.Cut(line, "#")
		words := split(line)
		if len(words) == 0 {
			continue
		}
		switch strings.ToLower(words[0]) {
		case "host":
			flush()
			for _, alias := range words[1:] {
				// Patterns name no host, and one like an option cannot be meant.
				if !strings.HasPrefix(alias, "!") && !strings.HasPrefix(alias, "-") && !strings.ContainsAny(alias, "*?") {
					aliases = append(aliases, alias)
				}
			}
		case "match":
			flush()
		case "hostname":
			if hostName == "" && len(words) > 1 {
				hostName = words[1]
			}
		case "include":
			flush()
			for _, pattern := range words[1:] {
				if rest, ok := strings.CutPrefix(pattern, "~/"); ok {
					pattern = filepath.Join(r.home, rest)
				} else if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(r.dir, pattern)
				}
				files, _ := filepath.Glob(pattern)
				for _, f := range files {
					_ = r.file(f) // ssh goes on without one it cannot read
				}
			}
		}
	}
	flush()
	return nil
}

// split cuts a line into words; quotes hold one with spaces together.
func split(line string) (words []string) {
	var quote rune
	word := ""
	for _, r := range line + "\n" {
		switch {
		case r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote = r
		case quote == 0 && strings.ContainsRune(" \t\r\n", r):
			if word != "" {
				words = append(words, word)
			}
			word = ""
		default:
			word += string(r)
		}
	}
	return words
}
