package git

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const maxTreeDepth = 64

// BlobHasher computes a git blob object id: SHA-1 over "blob <len>\0<bytes>".
type BlobHasher struct {
	h              hash.Hash
	declared, seen uint64
}

// NewBlobHasher takes the byte count Update will be fed.
func NewBlobHasher(declared uint64) *BlobHasher {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", declared)
	return &BlobHasher{h: h, declared: declared}
}

// Update feeds content.
func (b *BlobHasher) Update(p []byte) {
	b.seen += uint64(len(p))
	b.h.Write(p)
}

// Write is Update as an io.Writer.
func (b *BlobHasher) Write(p []byte) (int, error) {
	b.Update(p)
	return len(p), nil
}

// Finish returns the hex oid, or false when the fed length differs.
func (b *BlobHasher) Finish() (string, bool) {
	if b.seen != b.declared {
		return "", false
	}
	return hex.EncodeToString(b.h.Sum(nil)), true
}

func blobOID(data []byte) string {
	h := NewBlobHasher(uint64(len(data)))
	h.Update(data)
	oid, _ := h.Finish()
	return oid
}

// IsSafeTreeEntryName rejects names that could leave their directory.
func IsSafeTreeEntryName(name []byte) bool {
	switch string(name) {
	case "", ".", "..":
		return false
	}
	if bytes.ContainsAny(name, "\x00/\\") {
		return false
	}
	return runtime.GOOS != "windows" || !bytes.ContainsRune(name, ':')
}

type object struct {
	kind string
	size uint64
	data []byte
}

var errMalformedTree = errors.New("malformed tree object")

func objectNotFound(oid string) error {
	return fmt.Errorf("An object with id %s could not be found", oid)
}

// catFile reads objects from gitDir in one git process. With contents false only
// type and size are filled in. A missing object is left out of the result.
func catFile(gitDir string, oids []string, contents bool) (map[string]object, error) {
	out := make(map[string]object, len(oids))
	err := catFileEach(gitDir, oids, contents, func(oid string, o object, body io.Reader) error {
		if body != nil {
			o.data = make([]byte, o.size)
			if _, err := io.ReadFull(body, o.data); err != nil {
				return err
			}
		}
		out[oid] = o
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// catFileEach hands visit one object at a time as git writes it, so nothing but
// what visit keeps stays in memory. body is nil without contents.
func catFileEach(gitDir string, oids []string, contents bool, visit func(oid string, o object, body io.Reader) error) error {
	if len(oids) == 0 {
		return nil
	}
	mode := "--batch-check"
	if contents {
		mode = "--batch"
	}
	for _, oid := range oids {
		if !isSHA(oid) {
			return fmt.Errorf("invalid object id '%s'", oid)
		}
	}
	cmd := plumbing(context.Background(), remote{}, "--git-dir="+gitDir, "cat-file", mode)
	return pipe(cmd, strings.NewReader(strings.Join(oids, "\n")+"\n"), func(r *bufio.Reader) error {
		for _, oid := range oids {
			header, err := r.ReadString('\n')
			if err != nil {
				return err
			}
			fields := strings.Fields(header)
			if len(fields) == 2 && fields[1] == "missing" {
				continue
			}
			if len(fields) != 3 {
				return fmt.Errorf("unexpected cat-file header %q", header)
			}
			o := object{kind: fields[1]}
			if o.size, err = strconv.ParseUint(fields[2], 10, 64); err != nil {
				return err
			}
			var body io.Reader
			if contents {
				body = io.LimitReader(r, int64(o.size))
			}
			if err := visit(oid, o, body); err != nil {
				return err
			}
			if contents {
				// What visit left, and the trailing LF.
				if _, err := io.Copy(io.Discard, body); err != nil {
					return err
				}
				if _, err := r.Discard(1); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// pipe runs cmd with its stdout handed to read as it arrives.
func pipe(cmd *exec.Cmd, stdin io.Reader, read func(*bufio.Reader) error) error {
	stdout, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := runTo(cmd, stdin, w)
		w.Close()
		done <- err
	}()
	readErr := read(bufio.NewReader(stdout))
	stdout.Close() // a reader that gave up must not leave git blocked
	runErr := <-done
	// Short output means git failed: its stderr says why.
	if runErr != nil && (readErr == nil || errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF)) {
		return runErr
	}
	return readErr
}

const (
	modeMask   = 0o170000
	modeTree   = 0o040000
	modeBlob   = 0o100000
	modeLink   = 0o120000
	modeCommit = 0o160000
)

type rawEntry struct {
	mode      uint64
	name, oid string
}

func (e rawEntry) isTree() bool { return e.mode&modeMask == modeTree }

func parseTree(o object) ([]rawEntry, error) {
	var out []rawEntry
	for data := o.data; len(data) > 0; {
		space := bytes.IndexByte(data, ' ')
		nul := bytes.IndexByte(data, 0)
		if space < 0 || nul < space || len(data) < nul+21 {
			return nil, errMalformedTree
		}
		mode, err := strconv.ParseUint(string(data[:space]), 8, 16)
		if err != nil {
			return nil, errMalformedTree
		}
		out = append(out, rawEntry{
			mode: mode,
			name: string(data[space+1 : nul]),
			oid:  hex.EncodeToString(data[nul+1 : nul+21]),
		})
		data = data[nul+21:]
	}
	return out, nil
}

// readTrees loads root and every sub-tree, one git process per depth level. A
// sub-tree that is missing or not a tree has no entry in the result.
func readTrees(gitDir, root string) (map[string][]rawEntry, error) {
	trees := map[string][]rawEntry{}
	level := []string{root}
	for len(level) > 0 {
		objects, err := catFile(gitDir, level, true)
		if err != nil {
			return nil, err
		}
		var next []string
		queued := map[string]bool{}
		for _, oid := range level {
			if objects[oid].kind != "tree" {
				continue
			}
			entries, err := parseTree(objects[oid])
			if err != nil {
				return nil, err
			}
			trees[oid] = entries
			for _, e := range entries {
				if _, done := trees[e.oid]; e.isTree() && !done && !queued[e.oid] {
					queued[e.oid] = true
					next = append(next, e.oid)
				}
			}
		}
		level = next
	}
	return trees, nil
}

// MaterializeTree writes the regular files of a tree in gitDir under dest. Like
// the Rust version it writes as it walks, so an error leaves what came before.
// shortcut: one git process per object (nothing calls it yet); batch the reads
// if something does.
func MaterializeTree(gitDir, treeOID, dest string) error {
	return materializeTree(gitDir, treeOID, dest, 0)
}

func materializeTree(gitDir, treeOID, dest string, depth int) error {
	if depth > maxTreeDepth {
		return fmt.Errorf("max git tree depth %d exceeded", maxTreeDepth)
	}
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return err
	}
	read := func(oid string) (object, error) {
		objects, err := catFile(gitDir, []string{oid}, true)
		if _, ok := objects[oid]; !ok && err == nil {
			err = objectNotFound(oid)
		}
		return objects[oid], err
	}
	tree, err := read(treeOID)
	if err != nil {
		return err
	}
	if tree.kind != "tree" {
		return objectNotFound(treeOID)
	}
	entries, err := parseTree(tree)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !IsSafeTreeEntryName([]byte(e.name)) {
			return errors.New("unsafe git tree entry name: " + lossy(e.name))
		}
		target := filepath.Join(dest, lossy(e.name))
		switch {
		case e.isTree():
			if err := materializeTree(gitDir, e.oid, target, depth+1); err != nil {
				return err
			}
		case e.mode&modeMask == modeBlob:
			blob, err := read(e.oid)
			if err != nil {
				return err
			}
			if err := os.WriteFile(target, blob.data, 0o666); err != nil {
				return err
			}
		}
	}
	return nil
}
