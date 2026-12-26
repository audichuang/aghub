package git

// Whether the git program gets through to a repository: for flows that hand git
// to another program, and so that a git that hangs costs seconds, once.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/paths"
)

// Obstructed reports that err, git's on its way to address, is git being stopped
// by something a plain download gets around. A refused credential or a ref that
// does not exist are answers, not obstacles. downloads tries such a download
// when a token went with the request, else nil.
func Obstructed(address string, err error, downloads func() bool) bool {
	// Not with quoted parts cut out, as mapGitError does: git's "didn't" would
	// open a quote and swallow the words looked for.
	text := strings.ToLower(err.Error())
	has := func(markers ...string) bool {
		return slices.ContainsFunc(markers, func(m string) bool { return strings.Contains(text, m) })
	}
	switch {
	case has("connect tunnel failed", "from proxy", "after connect"), AsksForProxyPassword(address, err):
		return true
	case downloads != nil && has("error: 403"):
		// A proxy that refuses git says what a server that refuses the token does.
		// Only the server refuses the download as well.
		return downloads()
	case has("authentication failed", "could not obtain credentials", "could not read username",
		"could not read password", "error: 401"):
		return false
	case has("any ref that matched", "couldn't find remote ref", "not found in upstream", "invalid ref name",
		"repository not found", "not exported", "does not appear to be a git repository"),
		has("fatal: repository") && has(" not found"):
		return false
	}
	return true
}

// ErrNoGit is Reach without a git program.
var ErrNoGit = errors.New("git is not installed (not on PATH)")

// Hang is a git that gave no answer within After.
type Hang struct{ After time.Duration }

const noAnswer = "no answer within "

func (h Hang) Error() string { return noAnswer + h.After.Round(time.Second/10).String() }

var (
	// ReachTimeout is the least git gets to list the refs of a repository.
	ReachTimeout = 6 * time.Second
	// Patience is what a patient Reach adds, for a second try beside the first.
	Patience = 14 * time.Second
	// WatchAfter is how long a git command runs before Reach is asked about it.
	WatchAfter = 2 * time.Second
)

// quietSSH keeps ssh from asking anything.
func quietSSH() []string {
	if os.Getenv("GIT_SSH_COMMAND") != "" || os.Getenv("GIT_SSH") != "" {
		return nil
	}
	return []string{"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=yes"}
}

// ErrTooSlow is a Download that was not done within DownloadTimeout.
var ErrTooSlow = errors.New("operation timed out")

// DownloadTimeout bounds Download: what aghub gives a fetch of its own.
var DownloadTimeout = 30 * time.Second

// Download is nil when a real download through git gets through to one of the
// addresses. Listing refs, as Reach does, can work where every pack breaks. It
// fetches ref (nil = the default branch) shallow and bare, as GitShallow does, and
// throws it away. A connection under 1000 bytes a second for 15 s counts as a
// stall, which git reports as a failed RPC; one that is only slow ends in
// ErrTooSlow. The error is the first address's; KindTempDirFailed when this
// machine, not the network, is what failed.
func Download(ctx context.Context, ref *string, addresses ...string) error {
	var first error
	for _, address := range addresses {
		err := download(ctx, ref, address)
		if err == nil {
			return nil
		}
		first = cmp.Or(first, err)
	}
	return first
}

func download(ctx context.Context, ref *string, address string) error {
	dir, err := tempDir()
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, DownloadTimeout)
	defer cancel()
	r := remoteFor(address)
	r.env = append(append(r.env, quietSSH()...), "GIT_HTTP_LOW_SPEED_LIMIT=1000", "GIT_HTTP_LOW_SPEED_TIME=15")
	// By fetch, not "clone --no-tags", which git 2.8 to 2.13 refuses.
	full := "HEAD"
	if ref != nil {
		full, err = findRemoteRef(ctx, r, *ref, true)
	}
	if err == nil {
		err = fetchDetached(ctx, r, full, dir, plumbing)
	}
	if err == nil {
		return nil
	}
	// Asked too, as git has removed its files and the disk may have room again.
	if full := noRoom(); full != "" || DiskFull(err) {
		return &Error{Kind: KindTempDirFailed, Msg: err.Error() + full}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrTooSlow
	}
	return err
}

// HideHome writes ~ for the user's home directory, which git names in errors
// about its own files, with either slash.
func HideHome(text string) string {
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		return text
	}
	slashed := filepath.ToSlash(home)
	return strings.NewReplacer(home, "~", slashed, "~", strings.ReplaceAll(slashed, "/", `\`), "~").Replace(text)
}

// Reason is the line of err, git's, that says why, without credentials.
func Reason(err error) string {
	if strings.Contains(err.Error(), "executable file not found") {
		return ErrNoGit.Error()
	}
	message := err.Error()
	var e *Error
	if errors.As(err, &e) {
		message = strings.TrimPrefix(e.Msg, "Fetch failed: ")
	}
	// git's own output leads with progress lines and temp paths.
	lines := strings.Split(strings.TrimSpace(message), "\n")
	reason := lines[len(lines)-1]
	// A broken download says why above "fatal: early EOF" and the like, and
	// "error: " is how an older git refuses an option, above its usage text.
	for _, prefix := range []string{"error: RPC failed", "fatal: ", "error: unknown option"} {
		if i := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, prefix) }); i >= 0 {
			reason = lines[i]
			break
		}
	}
	return HideHome(RedactURLUserinfo(strings.TrimSpace(reason)))
}

// Reach lists the refs of each address at once and returns nil as soon as one
// answers, or when a failure is not the network's.
//
// A git that does not answer may be a slow network's, so the host's web server is
// asked beside it: git, which makes two or three requests, gets six times what
// that one took, and LsRemoteTimeout as long as the web does not answer either.
// Past that the error is a Hang, which Hangs remembers if the web did answer.
//
// That still takes a git that is slow by itself (a virus scanner, a busy machine)
// for one that hangs. patient is for a caller who cannot undo what follows: a
// second try starts then, in case the first got stuck, and both get Patience.
func Reach(ctx context.Context, patient bool, addresses ...string) error {
	if _, err := exec.LookPath("git"); err != nil && !errors.Is(err, exec.ErrDot) {
		return ErrNoGit
	}
	env := quietSSH()
	type answer struct {
		i   int
		err error
	}
	answers, left := make(chan answer), len(addresses)
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		for range left { // or this program could end before they do
			<-answers
		}
	}()
	ask := func(i int) {
		_, err := lsRemote(ctx, remoteFor(addresses[i]), env...)
		answers <- answer{i, err}
	}
	for i := range addresses {
		go ask(i)
	}
	start, limit, onWeb := time.Now(), LsRemoteTimeout, false
	web := make(chan bool, 1)
	go func() { web <- WebAnswers(addresses[0]) }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	var why error // the first address's
	again := false
	for left > 0 {
		select {
		case a := <-answers:
			left--
			if a.err == nil {
				ForgetHang(addresses[0])
				return nil
			}
			if a.i == 0 {
				why = a.err
			}
		case onWeb = <-web:
			if onWeb && !again {
				limit = min(limit, max(ReachTimeout, 6*time.Since(start)))
				timer.Reset(limit - time.Since(start))
			}
		case <-timer.C:
			if patient && !again {
				again = true
				left++
				go ask(0)
				limit += Patience
				timer.Reset(Patience)
				continue
			}
			if onWeb {
				rememberHang(hostOf(addresses[0]), limit, patient)
			}
			return Hang{limit}
		}
	}
	if ctx.Err() != nil || !Obstructed(addresses[0], why, nil) {
		return nil
	}
	return why
}

// WebAnswers reports that the web server of address says anything at all; tests
// without a network replace it.
var WebAnswers = func(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	res, err := webDo(time.Time{}, "HEAD", u.Scheme+"://"+u.Host+"/", nil, "", false)
	if err != nil {
		return false
	}
	res.Body.Close()
	return true
}

// ButAnswers ends the error of a git that ran out of time at a host that lists
// its refs: a repository too large for the time, not a network that blocks git.
const ButAnswers = ", though the host answers git"

// hostAnswers is where watch leaves for runPlumbing that Reach got through.
type hostAnswers struct{}

// watch is the context for a git command to address. It ends with a Hang when git
// turns out not to get through; a command that ends soon costs nothing extra. The
// caller then has another way to fetch, or comes back with Unhurried. The cancel
// waits for the git Reach started, or this program could end before it does.
func watch(ctx context.Context, address string) (context.Context, context.CancelFunc) {
	answers, done := new(atomic.Bool), make(chan struct{})
	ctx, cancel := context.WithCancelCause(context.WithValue(ctx, hostAnswers{}, answers))
	if !strings.HasPrefix(address, "https://") {
		close(done)
	} else {
		go func() {
			defer close(done)
			select {
			case <-ctx.Done():
				return
			case <-time.After(WatchAfter):
			}
			if isSlow(address) {
				return
			}
			var hang Hang
			if err := Reach(ctx, false, address); errors.As(err, &hang) {
				cancel(hang)
			} else if err == nil && ctx.Err() == nil {
				answers.Store(true)
			}
		}()
	}
	return ctx, func() {
		cancel(nil)
		<-done
	}
}

// ── hosts where git hung ──

// hangsFor is how long a host counts as one where git hangs. Not longer: a server
// outlives the network it started on.
const hangsFor = 10 * time.Minute

type hostHang struct {
	After time.Duration `json:"after"`
	Sure  bool          `json:"sure"` // a patient Reach found it
	// Slow is no hang but the opposite: git takes long and gets there.
	Slow bool      `json:"slow,omitempty"`
	At   time.Time `json:"at"`
}

// helpersKey is where git's credential helpers have their hang, beside the hosts.
const helpersKey = "credential helpers"

// hangs is by host. It is also on disk, for the next command. That file is only a
// hint, so nothing that goes wrong with it is an error.
var hangs struct {
	sync.Mutex
	hosts map[string]hostHang
}

func hangsFile() string { return paths.Join(paths.AppDataDir(), "cache/git-hangs.json") }

// recentHangs is what still counts, of this process and of the disk.
func recentHangs() map[string]hostHang {
	var all map[string]hostHang
	if data, err := os.ReadFile(hangsFile()); err != nil || json.Unmarshal(data, &all) != nil || all == nil {
		all = map[string]hostHang{}
	}
	for host, h := range hangs.hosts {
		if h.At.After(all[host].At) {
			all[host] = h
		}
	}
	for host, h := range all {
		if age := time.Since(h.At); age < 0 || age > hangsFor {
			delete(all, host)
		}
	}
	return all
}

func changeHangs(change func(map[string]hostHang)) {
	hangs.Lock()
	defer hangs.Unlock()
	hangs.hosts = recentHangs()
	change(hangs.hosts)
	if data, err := json.Marshal(hangs.hosts); err == nil && os.MkdirAll(paths.Join(paths.AppDataDir(), "cache"), 0o777) == nil {
		_ = atomicfile.WriteFile(hangsFile(), data, 0o600)
	}
}

func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// Hangs is the Hang lately found at the host of address, zero for none, and
// whether a patient Reach found it.
func Hangs(address string) (hang Hang, sure bool) {
	return hangOf(hostOf(address))
}

func hangOf(key string) (Hang, bool) {
	hangs.Lock()
	defer hangs.Unlock()
	h := recentHangs()[key]
	return Hang{h.After}, h.Sure
}

func rememberHang(key string, after time.Duration, sure bool) {
	changeHangs(func(all map[string]hostHang) {
		all[key] = hostHang{After: after, Sure: sure || all[key].Sure, At: time.Now()}
	})
}

// CutShort reports that err is watch's: git was ended before the time it normally
// gets, so it may just be slow.
func CutShort(address string, err error) bool {
	hang, _ := Hangs(address)
	if hang.After == 0 { // another source of the host is being given all its time
		return isSlow(address) && strings.Contains(err.Error(), noAnswer)
	}
	return hang.After < LsRemoteTimeout && strings.Contains(err.Error(), hang.Error())
}

// Unhurried runs ask with git given all its time at the host of address. When git
// gets there, later commands do not cut it short either.
func Unhurried(address string, ask func() error) error {
	key := hostOf(address)
	hang, sure := hangOf(key)
	changeHangs(func(all map[string]hostHang) { all[key] = hostHang{Slow: true, At: time.Now()} })
	err := ask()
	if err != nil && Obstructed(address, err, nil) {
		rememberHang(key, cmp.Or(hang.After, ReachTimeout), sure)
	}
	return err
}

func isSlow(address string) bool {
	hangs.Lock()
	defer hangs.Unlock()
	return recentHangs()[hostOf(address)].Slow
}

// ForgetHang makes the next command ask git again at the host of address.
func ForgetHang(address string) { forgetHang(hostOf(address)) }

func forgetHang(key string) {
	if hang, _ := hangOf(key); hang.After > 0 {
		changeHangs(func(all map[string]hostHang) { delete(all, key) })
	}
}
