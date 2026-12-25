//go:build windows && winfail

package winfail

import (
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
)

// fault is something that goes wrong around one run. apply arranges it and
// registers its undoing in w.undo.
type fault struct {
	name  string
	apply func(w *world, path string)
}

type outcome struct {
	before, after, again tree
	res, rerun           result
}

// attempt runs c on bin with f in the way, then again with nothing in the way.
func attempt(t testing.TB, bin string, c command, f fault, target string, place ...placement) outcome {
	t.Helper()
	w := newWorld(t, place...)
	defer w.close()
	w.setup(c)
	o := outcome{before: w.snapshot()}
	f.apply(w, w.real(target))
	w.fault = f.name + " " + target
	o.res = w.run(bin, c.args)
	w.release()
	o.after = w.snapshot()
	o.rerun = w.run(bin, c.args)
	o.again = w.snapshot()
	return o
}

// partial is a rerun of a command that had done some or all of its work: a
// batch is refused for the rows already there, a marketplace add for the entry
// already listed. Only the files say whether it worked.
func partial(res result) bool {
	return strings.Contains(res.stdout, " ok, ") && strings.Contains(res.stdout, " failed") ||
		strings.Contains(res.stderr, "the marketplace list shows no new entry")
}

// broken lists what a run did against the rules every write keeps.
func broken(ref reference, o outcome) []string {
	var out []string
	v := judge(o.before, ref.after, o.after)
	out = append(out, v.torn...)
	if len(v.leftovers) > 0 {
		out = append(out, "left "+strings.Join(v.leftovers, ", "))
	}
	switch {
	case o.res.code == 0 && !v.new:
		out = append(out, "reported success without the new state")
	case o.res.code != 0 && !strings.Contains(o.res.stderr+o.res.stdout, "rror") && !strings.Contains(o.res.stdout, "FAILED") &&
		!strings.Contains(o.res.stdout, `"error"`):
		out = append(out, "failed without saying why")
	}
	// The next normal run works.
	again := judge(o.before, ref.after, o.again)
	if !again.new || !v.new && o.rerun.code != 0 && !partial(o.rerun) {
		out = append(out, "the next run does not work: "+o.rerun.String()+" "+strings.Join(again.torn, "; "))
	}
	return out
}

// headline is a broken rule without the file contents.
func headline(b string) string {
	first, _, _ := strings.Cut(b, "\n")
	return first
}

// scenario runs one fault on one target for both builds and judges this one.
func scenario(t testing.TB, r *report, c command, ref reference, f fault, target string, place ...placement) (ours, rust outcome) {
	t.Helper()
	r.cases++
	where := c.name + " | " + f.name + " | " + target
	ours = attempt(t, goBin, c, f, target, place...)
	rust = attempt(t, oracleBin, c, f, target, place...)
	bad := broken(ref, ours)
	rustBad := broken(ref, rust)
	for _, b := range bad {
		// Shared only if Rust breaks the same rule on the same file and ends
		// the same way.
		both := ours.res.code == rust.res.code && slices.ContainsFunc(rustBad, func(o string) bool { return headline(o) == headline(b) })
		switch {
		case both:
			r.fail(where, "broken in both builds: %s\ngo %s\nrust %s", b, ours.res, rust.res)
		// The agents detached before the held file stay detached.
		case c.name == "inference delete" && refusedHeld(where, ours, rust) && strings.HasPrefix(b, "$D/"+inference.FileName+" is neither version"):
			r.note("deliberately differs: "+heldReason+" (the agents before it are already detached)", where)
			r.example(heldReason, "go %s\nrust %s", ours.res, rust.res)
		default:
			r.fail(where, "broken: %s\ngo %s\nrust %s", b, ours.res, rust.res)
		}
	}
	same := ours.res == rust.res && diff(rust.after, ours.after) == ""
	switch {
	case same:
	case len(bad) > 0:
	default:
		if reason := deliberate(where, ref, ours, rust, rustBad); reason != "" {
			r.note("deliberately differs: "+reason, where)
			r.example(reason, "go %s\nrust %s", ours.res, rust.res)
			return
		}
		r.fail(where, "differs from Rust\nrust %s\ngo %s\n%s", rust.res, ours.res, diff(rust.after, ours.after))
	}
	return
}

func targets(ref reference) (files, dirs []string) {
	files = append(files, ref.written...)
	read := ref.read
	files = append(files, read[:min(len(read), 4)]...)
	files = slices.DeleteFunc(files, func(p string) bool { return ref.before[p] == "" })
	for _, p := range ref.written {
		for {
			i := strings.LastIndex(p, "/")
			if i < 0 {
				break
			}
			p = p[:i]
			// Never the home or the world itself.
			if p == "~" || p == "$W" {
				break
			}
			if ref.before[p] == "dir" || (ref.before[p] == "" && (p == "$P" || p == "$D")) {
				dirs = append(dirs, p)
			}
		}
	}
	slices.Sort(files)
	slices.Sort(dirs)
	return slices.Compact(files), slices.Compact(dirs)
}
