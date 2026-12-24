package skills

import (
	"os"
	"strings"

	"github.com/audichuang/aghub/go/internal/paths"
)

// Shape is what one (referrer, master) pair looks like on disk. Observation
// only: it cannot see the lock.
type Shape int

const (
	// ShapeConformant is a link reaching the Master in one hop.
	ShapeConformant Shape = iota
	// ShapeAbsent is nothing at the Referrer path: not granted.
	ShapeAbsent
	// ShapeUnmigratedCopy is a real skill directory and no Master.
	ShapeUnmigratedCopy
	// ShapeForeignDir is a real directory that is not a skill, only a name
	// collision (a category folder): leave it alone.
	ShapeForeignDir
	// ShapeAliasedMaster is the Master itself, reached through a linked parent.
	ShapeAliasedMaster

	// The rest are violations.

	ShapeChain             // a link to another link
	ShapeForeignTarget     // a link that does not reach this Master
	ShapeDangling          // a link that reaches nothing
	ShapeForkedCopy        // a real skill directory beside a live Master
	ShapeMasterIsLink      // the store must hold real directories
	ShapeMasterIsNotADir   // something else sits at the Master path
	ShapeReferrerIsNotADir // neither a link nor a directory at the Referrer
)

// ClassifyShape classifies one pair; master is the skill's directory in the
// store. via is the intermediate link of a ShapeChain.
func ClassifyShape(referrer, master string) (shape Shape, via string) {
	masterExists := entryExists(master)
	// First, or one bad Master reads as a fault in every Referrer.
	if masterExists && isLink(master) {
		return ShapeMasterIsLink, ""
	}
	// A file there would let every Referrer pointing at it certify.
	if masterExists && !isDir(master) {
		return ShapeMasterIsNotADir, ""
	}

	linked := isLink(referrer)
	if !entryExists(referrer) && !linked {
		return ShapeAbsent, ""
	}
	// Identity before anything that could lead to a deletion: through a linked
	// parent the Master lstats as a real directory.
	if !linked && sameObject(referrer, master) {
		return ShapeAliasedMaster, ""
	}
	if linked {
		target, err := canonical(referrer)
		if err != nil {
			return ShapeDangling, ""
		}
		// The Master must resolve on its own: two failures are not equal.
		real, err := canonical(master)
		if err != nil || target != real {
			return ShapeForeignTarget, ""
		}
		// Equal endpoints are not enough: npx leaves a chain ending at the Master.
		if hop, ok := oneHopTarget(referrer); ok && isLink(hop) {
			return ShapeChain, hop
		}
		return ShapeConformant, ""
	}
	if !isDir(referrer) {
		return ShapeReferrerIsNotADir, ""
	}
	// An unreadable marker counts as a skill here, so it ends in a refusal.
	switch {
	case rootMarker(referrer) == markerAbsent:
		return ShapeForeignDir, ""
	case masterExists:
		return ShapeForkedCopy, ""
	}
	return ShapeUnmigratedCopy, ""
}

// entryExists is "is there an entry here at all", a dangling link included.
func entryExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func sameObject(a, b string) bool {
	x, errA := canonical(a)
	y, errB := canonical(b)
	return errA == nil && errB == nil && x == y
}

// oneHopTarget is where link points, resolved against its own directory; the OS
// answers any ".." in it.
func oneHopTarget(link string) (string, bool) {
	target, err := os.Readlink(link)
	if err != nil {
		return "", false
	}
	parent, _ := splitLeaf(link)
	return paths.Join(parent, target), true
}

// splitLeaf cuts the last name off path without cleaning the rest.
func splitLeaf(path string) (parent, leaf string) {
	trimmed := strings.TrimRight(path, string(os.PathSeparator)+"/")
	i := strings.LastIndexFunc(trimmed, func(r rune) bool { return r < 128 && os.IsPathSeparator(byte(r)) })
	if i < 0 {
		return "", trimmed
	}
	return trimmed[:i+1], trimmed[i+1:]
}

// entryIdentity says which entry path is: the parent resolved, the leaf as
// spelled, so that a Referrer never reads as the Master it points at.
func entryIdentity(path string) string {
	parent, leaf := splitLeaf(path)
	if leaf == "" || leaf == ".." || leaf == "." {
		return paths.ResolveExisting(path)
	}
	return paths.Join(paths.ResolveExisting(parent), leaf)
}
