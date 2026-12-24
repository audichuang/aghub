package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	mygo "github.com/egoist/mygo"

	"github.com/audichuang/aghub/go-desktop/internal/store"
)

const logName = "aghub"

// startLog sends slog and package log to stderr and to aghub.log, in the line
// format the log viewer parses (src-tauri/src/commands/logging.rs).
func startLog(c store.LogConfig) (io.Closer, error) {
	file := &logFile{maxSize: int64(c.MaxFileSizeMB) << 20, keep: int(c.MaxArchives), now: time.Now}
	dir, err := app.Path(mygo.PathLogs)
	if err == nil {
		file.dir = dir
		err = file.start()
	}
	// The file first: a windowsgui exe has no stderr to write to.
	out := []io.Writer{file, os.Stderr}
	if err != nil {
		out = out[1:]
	}
	slog.SetDefault(slog.New(lineHandler{&sync.Mutex{}, out}))
	return file, err
}

type lineHandler struct {
	mu  *sync.Mutex
	out []io.Writer
}

func (h lineHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelInfo }

func (h lineHandler) Handle(_ context.Context, r slog.Record) error {
	var line strings.Builder
	fmt.Fprintf(&line, "%s %s [aghub] %s", r.Time.Format(time.RFC3339Nano), r.Level, r.Message)
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&line, " %s", a)
		return true
	})
	line.WriteByte('\n')
	h.mu.Lock()
	defer h.mu.Unlock()
	var errs []error
	for _, w := range h.out {
		_, err := io.WriteString(w, line.String())
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// shortcut: attributes and groups given to With are dropped; nothing here uses
// them.
func (h lineHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h lineHandler) WithGroup(string) slog.Handler      { return h }

// logFile rotates as tauri-plugin-log 2.10.2's RotatingFile does with KeepSome.
type logFile struct {
	dir     string
	maxSize int64
	keep    int
	now     func() time.Time
	file    *os.File
	size    int64
}

func (l *logFile) path() string { return filepath.Join(l.dir, logName+".log") }

func (l *logFile) start() error {
	if err := l.open(); err != nil {
		return err
	}
	if l.size >= l.maxSize {
		return l.rotate()
	}
	return l.prune()
}

func (l *logFile) open() error {
	f, err := os.OpenFile(l.path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.file, l.size = f, info.Size()
	return nil
}

func (l *logFile) Close() error {
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func (l *logFile) Write(line []byte) (int, error) {
	if l.file == nil {
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	if l.size > 0 && l.size+int64(len(line)) > l.maxSize {
		if err := l.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := l.file.Write(line)
	l.size += int64(n)
	return n, err
}

func (l *logFile) rotate() error {
	if err := l.Close(); err != nil {
		return err
	}
	name := filepath.Join(l.dir, logName+"_"+l.now().Format("2006-01-02_15-04-05"))
	to := name + ".log"
	for n := 1; ; n++ {
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return err
		}
		to = fmt.Sprintf("%s_%d.log", name, n)
	}
	if err := os.Rename(l.path(), to); err != nil {
		return err
	}
	if err := l.prune(); err != nil {
		return err
	}
	return l.open()
}

// prune removes the oldest archives over the limit; their names sort by date.
func (l *logFile) prune() error {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return err
	}
	var old []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), logName+"_") && strings.HasSuffix(e.Name(), ".log") {
			old = append(old, e.Name())
		}
	}
	slices.Sort(old)
	for _, name := range old[:max(0, len(old)-l.keep)] {
		if err := os.Remove(filepath.Join(l.dir, name)); err != nil {
			return err
		}
	}
	return nil
}
