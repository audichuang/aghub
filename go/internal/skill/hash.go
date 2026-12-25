package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// Bounds: the hash runs over untrusted fetched content.
const (
	MaxFiles      = 10_000
	MaxTotalBytes = 256 << 20
	MaxDepth      = 64
)

// EmptySkillsLockDigest is SHA-256 of nothing, the legacy aghub placeholder.
const EmptySkillsLockDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// ErrUncovered: the walk skipped an entry, so two trees differing only there
// would hash equal.
var ErrUncovered = errors.New("skill folder holds entries the folder hash does not cover")

// BoundsError reports a folder over the limits.
type BoundsError struct{ Detail string }

func (e *BoundsError) Error() string { return "skill folder exceeds bounds: " + e.Detail }

func hashIOError(err error) error {
	return &lock.Error{Kind: lock.IOError(err).Kind, Msg: "io error hashing skill folder: " + lock.IOError(err).Msg}
}

// IsPlaceholderDigest reports the empty-input placeholder.
func IsPlaceholderDigest(hash string) bool { return hash == EmptySkillsLockDigest }

// LockHashUnknown: a missing, empty or placeholder digest says nothing about the
// installed content.
func LockHashUnknown(hash *string) bool {
	return hash == nil || *hash == "" || IsPlaceholderDigest(*hash)
}

// File is one regular file of a skill folder.
type File struct {
	Rel    string // "/"-joined, lossy: what is hashed
	Path   string // on disk
	Native string // relative to the folder, as on disk
}

// CollectFiles lists every file the hash covers, in filesystem order.
func CollectFiles(dir string) ([]File, error) {
	files, _, err := collect(dir)
	return files, err
}

func collect(root string) (files []File, skipped bool, err error) {
	var total int64
	var walk func(dir, native string, depth int) error
	walk = func(dir, native string, depth int) error {
		if depth > MaxDepth {
			return &BoundsError{"max depth 64 exceeded"}
		}
		entries, err := readDir(dir)
		if err != nil {
			return hashIOError(err)
		}
		for _, e := range entries {
			path := join(dir, e.Name())
			info, err := os.Lstat(path)
			if err != nil {
				return hashIOError(err)
			}
			rel := e.Name()
			if native != "" {
				rel = join(native, rel)
			}
			switch mode := info.Mode(); {
			case mode.IsDir() && e.Name() != ".git" && e.Name() != "node_modules":
				if err := walk(path, rel, depth+1); err != nil {
					return err
				}
			case mode.IsRegular():
				if len(files)+1 > MaxFiles {
					return &BoundsError{"max files 10000 exceeded"}
				}
				if total += info.Size(); total > MaxTotalBytes {
					return &BoundsError{"max total bytes 268435456 exceeded"}
				}
				files = append(files, File{strings.ReplaceAll(lossy(rel), `\`, "/"), path, rel})
			default: // symlink, .git, node_modules, FIFO, socket, device
				skipped = true
			}
		}
		return nil
	}
	err = walk(root, "", 0)
	return files, skipped, err
}

// sortFiles orders as npx does (JS localeCompare).
func sortFiles(files []File) {
	slices.SortStableFunc(files, func(a, b File) int { return unidata.Compare(a.Rel, b.Rel) })
}

// EventKind is a step of FolderHashesWith's read of a file.
type EventKind int

// The steps, in order: FileBegin, any number of FileBytes, FileEnd.
const (
	FileBegin EventKind = iota
	FileBytes
	FileEnd
)

// FileEvent reports one step. Rel, Native and Len (the size the open file
// reports) are set on FileBegin, Bytes on FileBytes.
type FileEvent struct {
	Kind        EventKind
	Rel, Native string
	Len         uint64
	Bytes       []byte
}

func readFile(path string, total *int64, limit int64, open func(uint64), sink func([]byte)) error {
	f, err := os.Open(path)
	if err != nil {
		return hashIOError(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return hashIOError(err)
	}
	open(uint64(info.Size()))
	buf := make([]byte, 16<<10)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if *total += int64(n); *total > limit {
				return &BoundsError{fmt.Sprintf("max total bytes %d exceeded", limit)}
			}
			sink(buf[:n])
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return hashIOError(err)
		}
	}
}

func hashFiles(files []File) (string, error) {
	sortFiles(files)
	h := sha256.New()
	var total int64
	for _, f := range files {
		h.Write([]byte(f.Rel))
		if err := readFile(f.Path, &total, MaxTotalBytes, func(uint64) {}, func(b []byte) { h.Write(b) }); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FolderHash is npx `computeSkillFolderHash`: SHA-256 over each file's relative
// path then bytes, in localeCompare order, skipping symlinks, .git and
// node_modules.
func FolderHash(dir string) (string, error) {
	files, err := CollectFiles(dir)
	if err != nil {
		return "", err
	}
	return hashFiles(files)
}

// FolderHashWhere hashes only the files keep accepts, by native relative path.
func FolderHashWhere(dir string, keep func(native string) bool) (string, error) {
	files, err := CollectFiles(dir)
	if err != nil {
		return "", err
	}
	return hashFiles(slices.DeleteFunc(files, func(f File) bool { return !keep(f.Native) }))
}

// FolderHashCoveringAll is FolderHash, or ErrUncovered if anything was skipped.
func FolderHashCoveringAll(dir string) (string, error) {
	files, skipped, err := collect(dir)
	if err != nil {
		return "", err
	}
	if skipped {
		return "", ErrUncovered
	}
	return hashFiles(files)
}

// FolderHashes returns FolderHash and ComparisonHash from one read.
func FolderHashes(dir string) (raw, comparison string, err error) {
	return FolderHashesWith(dir, func(FileEvent) {})
}

// FolderHashesWith is FolderHashes, streaming every hashed file to onFile.
func FolderHashesWith(dir string, onFile func(FileEvent)) (raw, comparison string, err error) {
	files, err := CollectFiles(dir)
	if err != nil {
		return "", "", err
	}
	sortFiles(files)
	all, carried := sha256.New(), sha256.New()
	var total int64
	for _, f := range files {
		compared := CarriedIntoMaster(f.Native)
		all.Write([]byte(f.Rel))
		if compared {
			carried.Write([]byte(f.Rel))
		}
		err := readFile(f.Path, &total, MaxTotalBytes,
			func(n uint64) { onFile(FileEvent{Kind: FileBegin, Rel: f.Rel, Native: f.Native, Len: n}) },
			func(chunk []byte) {
				all.Write(chunk)
				if compared {
					carried.Write(chunk)
				}
				onFile(FileEvent{Kind: FileBytes, Bytes: chunk})
			})
		if err != nil {
			return "", "", err
		}
		onFile(FileEvent{Kind: FileEnd})
	}
	return hex.EncodeToString(all.Sum(nil)), hex.EncodeToString(carried.Sum(nil)), nil
}

// ExcludedFromMaster is the one answer to "does the Master copier leave this
// entry out?" (npx copyDirectory's list).
func ExcludedFromMaster(name string, dir bool) bool {
	return name == "metadata.json" || dir && (name == ".git" || name == "__pycache__" || name == "__pypackages__")
}

// CarriedIntoMaster reports whether the copier carries the file at the native
// relative path rel.
func CarriedIntoMaster(rel string) bool {
	parts := paths.Components(filepath.FromSlash(rel))
	for i, name := range parts {
		if ExcludedFromMaster(lossy(name), i+1 < len(parts)) {
			return false
		}
	}
	return true
}

// ComparisonHash hashes only what a Master would hold, so a Master compares
// equal to the folder it was copied from. Never for locks.
func ComparisonHash(dir string) (string, error) { return FolderHashWhere(dir, CarriedIntoMaster) }
