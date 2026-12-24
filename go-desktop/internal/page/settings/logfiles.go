package settings

// The log viewer's commands (src-tauri/src/commands/logging.rs) over the files
// internal/platform writes.

import (
	"archive/zip"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	currentLog = "aghub.log"
	logLimit   = 5000
)

type logEntry struct{ Timestamp, Level, Target, Message string }

type logStats struct {
	Entries, Files int
	Size           int64
	Dir            string
}

type logPage struct {
	Entries []logEntry
	Total   int
}

// reason drops the operation and path os errors repeat after a message that
// names them already.
func reason(err error) error {
	if p, ok := errors.AsType[*fs.PathError](err); ok {
		return p.Err
	}
	return err
}

// logFiles lists the .log files of dir in order.
func logFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		return nil, fmt.Errorf("failed to read log directory '%s': %w", dir, reason(err))
	}
	var out []string
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".log" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}

// logLines calls line for every line of every log file.
func logLines(files []string, line func(string)) error {
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("failed to read log file '%s': %w", path, err)
		}
		for l := range strings.Lines(string(b)) {
			line(strings.TrimRight(l, "\r\n"))
		}
	}
	return nil
}

// parseLogLine reads "{rfc3339} {LEVEL} [{target}] {message}".
func parseLogLine(line string) (logEntry, bool) {
	timestamp, rest, ok1 := strings.Cut(line, " ")
	level, rest, ok2 := strings.Cut(rest, " ")
	rest, ok3 := strings.CutPrefix(rest, "[")
	target, message, ok4 := strings.Cut(rest, "] ")
	return logEntry{timestamp, level, target, message}, ok1 && ok2 && ok3 && ok4
}

// readLog answers the newest entries of level ("" for all) matching search,
// logLimit at most; those without a time come last.
func readLog(dir, level, search string) (logPage, error) {
	files, err := logFiles(dir)
	if err != nil {
		return logPage{}, err
	}
	type timed struct {
		logEntry
		at     time.Time
		undone bool
	}
	var all []timed
	needle := strings.ToLower(search)
	if err := logLines(files, func(line string) {
		e, ok := parseLogLine(line)
		if !ok || level != "" && !strings.EqualFold(e.Level, level) {
			return
		}
		if needle != "" && !strings.Contains(strings.ToLower(e.Message), needle) && !strings.Contains(strings.ToLower(e.Target), needle) {
			return
		}
		at, err := time.Parse(time.RFC3339Nano, e.Timestamp)
		all = append(all, timed{e, at, err != nil})
	}); err != nil {
		return logPage{}, err
	}
	slices.SortStableFunc(all, func(a, b timed) int {
		if a.undone != b.undone {
			if a.undone {
				return 1
			}
			return -1
		}
		return cmp.Or(b.at.Compare(a.at), cmp.Compare(b.Timestamp, a.Timestamp))
	})
	page := logPage{Total: len(all)}
	for _, e := range all[:min(logLimit, len(all))] {
		page.Entries = append(page.Entries, e.logEntry)
	}
	return page, nil
}

func readLogStats(dir string) (logStats, error) {
	files, err := logFiles(dir)
	if err != nil {
		return logStats{}, err
	}
	stats := logStats{Files: len(files), Dir: dir}
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			return logStats{}, fmt.Errorf("failed to inspect log file '%s': %w", path, err)
		}
		stats.Size += info.Size()
	}
	err = logLines(files, func(line string) {
		if _, rest, ok := strings.Cut(line, " "); ok && strings.Contains(rest, " ") {
			stats.Entries++
		}
	})
	return stats, err
}

// clearLogs empties the file being written and removes the others.
func clearLogs(dir string) (int, error) {
	files, err := logFiles(dir)
	if err != nil {
		return 0, err
	}
	for cleared, path := range files {
		if filepath.Base(path) == currentLog {
			// The logger holds it open, for appending.
			err = os.Truncate(path, 0)
		} else {
			err = os.Remove(path)
		}
		if err == nil {
			continue
		}
		partial := ""
		if cleared == 1 {
			partial = "1 log file cleared before failure; "
		} else if cleared > 1 {
			partial = fmt.Sprintf("%d log files cleared before failure; ", cleared)
		}
		return 0, fmt.Errorf("%sfailed to clear log file '%s': %w", partial, path, reason(err))
	}
	return len(files), nil
}

// exportLogs writes the log files and a manifest of them into a ZIP at to.
func exportLogs(dir, to, version string, now time.Time) (err error) {
	files, err := logFiles(dir)
	if err != nil {
		return err
	}
	out, err := os.Create(to)
	if err != nil {
		return fmt.Errorf("failed to create zip: %w", err)
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	archive := zip.NewWriter(out)
	var total int64
	names := []string{}
	for _, path := range files {
		name := filepath.Base(path)
		n, err := addFile(archive, "logs/"+name, path)
		if err != nil {
			return fmt.Errorf("failed to read log file '%s': %w", path, err)
		}
		total += n
		names = append(names, name)
	}
	manifest, err := json.MarshalIndent(struct {
		AppVersion string   `json:"app_version"`
		OS         string   `json:"os"`
		OSVersion  string   `json:"os_version"`
		Arch       string   `json:"arch"`
		LogLevel   string   `json:"log_level"`
		Timestamp  string   `json:"timestamp"`
		LogFiles   []string `json:"log_files"`
		TotalSize  int64    `json:"total_log_size_bytes"`
	}{
		cmp.Or(version, "unknown"),
		// The names Rust's std::env::consts has.
		cmp.Or(map[string]string{"darwin": "macos"}[runtime.GOOS], runtime.GOOS),
		osVersion(),
		cmp.Or(map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH], runtime.GOARCH),
		"INFO", // what internal/platform logs
		now.Format(time.RFC3339Nano), names, total,
	}, "", "  ")
	if err != nil {
		return err
	}
	w, err := archive.Create("manifest.json")
	if err != nil {
		return err
	}
	if _, err := w.Write(manifest); err != nil {
		return err
	}
	return archive.Close()
}

func addFile(archive *zip.Writer, name, path string) (int64, error) {
	in, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	w, err := archive.Create(name)
	if err != nil {
		return 0, err
	}
	return io.Copy(w, in)
}
