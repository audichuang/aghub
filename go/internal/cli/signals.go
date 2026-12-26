package cli

import (
	"io"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

// signals is how a command that fetches ends on Ctrl-C: with its git and its temp
// folders gone. The other commands leave nothing, and just die.
type signals struct {
	got  atomic.Bool
	done chan struct{} // nil until stopOnSignal
}

// gate drops what an interrupted command still has to say.
type gate struct {
	io.Writer
	shut *atomic.Bool
}

func (g gate) Write(p []byte) (int, error) {
	if g.shut.Load() {
		return len(p), nil
	}
	return g.Writer.Write(p)
}

// stopOnSignal ends every fetch on a signal, waits until the command has cleaned
// up, a write under way included, and dies of the signal after all. A second one
// does not wait.
func (a *app) stopOnSignal() {
	s := &a.signals
	if s.done != nil {
		return
	}
	s.done = make(chan struct{})
	caught := make(chan os.Signal, 2)
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(sig) { // nohup
			signal.Notify(caught, sig)
		}
	}
	go func() {
		defer signal.Stop(caught)
		select {
		case <-s.done:
		case sig := <-caught:
			s.got.Store(true)
			git.Stop()
			select {
			case <-s.done:
			case <-caught:
			}
			die(sig)
		}
	}()
}

// over is the end of the command. It does not return when a signal is to end it.
func (s *signals) over() {
	if s.done == nil {
		return
	}
	close(s.done)
	if s.got.Load() {
		select {}
	}
}

func die(sig os.Signal) {
	signal.Reset(sig)
	if self, err := os.FindProcess(os.Getpid()); err == nil && self.Signal(sig) == nil {
		time.Sleep(time.Second)
	}
	interrupted := uint32(0xC000013A) // the exit code of Ctrl-C on Windows
	os.Exit(int(interrupted))
}
