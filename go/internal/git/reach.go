package git

// Whether the git program gets through to a repository: for flows that hand git
// to another program, and so that a git that hangs costs seconds, once.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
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

func (h Hang) Error() string { return "no answer within " + h.After.Round(time.Second/10).String() }

var (
	// ReachTimeout is the least git gets to list the refs of a repository.
	ReachTimeout = 6 * time.Second
	// WatchAfter is how long a git command runs before Reach is asked about it.
	WatchAfter = 2 * time.Second
)

// Reach lists the refs of each address at once and returns nil as soon as one
// answers, or when a failure is not the network's.
//
// A git that does not answer may be a slow network's, so the host's web server is
// asked beside it: git, which makes two or three requests, gets six times what
// that one took, and LsRemoteTimeout as long as the web does not answer either.
// Past that the error is a Hang, which Hangs remembers if the web did answer.
func Reach(ctx context.Context, addresses ...string) error {
	if _, err := exec.LookPath("git"); err != nil && !errors.Is(err, exec.ErrDot) {
		return ErrNoGit
	}
	var env []string
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		env = []string{"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=yes"}
	}
	type answer struct {
		i   int
		err error
	}
	answers, left := make(chan answer), len(addresses)
	ctx, cancel := context.WithCancel(context.WithValue(ctx, ownGroup{}, true))
	defer func() {
		cancel()
		for range left { // or this program could end before they do
			<-answers
		}
	}()
	for i, address := range addresses {
		go func() {
			_, err := lsRemote(ctx, remoteFor(address), env...)
			answers <- answer{i, err}
		}()
	}
	start, limit, onWeb := time.Now(), LsRemoteTimeout, false
	web := make(chan bool, 1)
	go func() { web <- WebAnswers(addresses[0]) }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	var why error // the first address's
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
			if onWeb {
				limit = min(limit, max(ReachTimeout, 6*time.Since(start)))
				timer.Reset(limit - time.Since(start))
			}
		case <-timer.C:
			if onWeb {
				rememberHang(addresses[0], limit)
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

// watch is the context for a git command to address. It ends with a Hang when git
// turns out not to get through; a command that ends soon costs nothing extra.
func watch(ctx context.Context, address string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	if strings.HasPrefix(address, "https://") {
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(WatchAfter):
			}
			var hang Hang
			if errors.As(Reach(ctx, address), &hang) {
				cancel(hang)
			}
		}()
	}
	return ctx, func() { cancel(nil) }
}

// ── hosts where git hung ──

// hangsFor is how long a host counts as one where git hangs. Not longer: a server
// outlives the network it started on.
const hangsFor = 10 * time.Minute

type hostHang struct {
	After  time.Duration `json:"after"`
	Checks int           `json:"checks"` // how many in a row found it
	At     time.Time     `json:"at"`
}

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

// Hangs is the Hang lately found at the host of address, and how many checks in a
// row found it: 0 for none.
func Hangs(address string) (Hang, int) {
	hangs.Lock()
	defer hangs.Unlock()
	h := recentHangs()[hostOf(address)]
	return Hang{h.After}, h.Checks
}

func rememberHang(address string, after time.Duration) {
	changeHangs(func(all map[string]hostHang) {
		host := hostOf(address)
		all[host] = hostHang{after, all[host].Checks + 1, time.Now()}
	})
}

// ForgetHang makes the next command ask git again at the host of address.
func ForgetHang(address string) {
	if _, checks := Hangs(address); checks > 0 {
		changeHangs(func(all map[string]hostHang) { delete(all, hostOf(address)) })
	}
}
