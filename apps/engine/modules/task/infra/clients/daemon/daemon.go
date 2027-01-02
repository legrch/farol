//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// Daemon asks Codex about the shared server of an account and to start it. The
// server is Codex's: all that ends with Daemon is the command it ran itself.
type Daemon struct {
	account    string
	scratch    string
	signatures clientport.Signatures
	sockets    controlSockets
	bounds     daemonBounds
	// life ends with Close, and every flight with it.
	life   context.Context
	end    context.CancelFunc
	mu     sync.Mutex
	flight *flight
	// digest of the managed executable that was last read and found signed. Only a
	// flight uses it.
	digest struct {
		stamp filesystemclient.Stamp
		value string
	}
}

type daemonBounds struct {
	flight  time.Duration
	version time.Duration
	start   time.Duration
	drain   time.Duration
	connect time.Duration
}

// flight is one observation, which every caller that asks during it shares.
type flight struct {
	host clientport.CodexHost
	// starts says that this flight may start the server.
	starts bool
	done   chan struct{}
	// starting is set before the start command: from then on a caller that does
	// not see the end of the flight does not know whether a server was started.
	starting atomic.Bool
	server   codex.Server
	// absent is a look that found that nothing runs, in a flight that may not
	// start: it has neither a server nor an error.
	absent bool
	err    error
}

// controlSockets is what is asked about the control socket of a server.
type controlSockets interface {
	Find(path string) (boundaryclient.ControlSocket, error)
	Silent(ctx context.Context, path string, bound time.Duration) bool
}

var _ clientport.CodexDaemon = (*Daemon)(nil)

// NewDaemon is inert. account is the home of the user, and scratch a private
// folder in which the commands run.
func NewDaemon(account, scratch string, signatures clientport.Signatures) *Daemon {
	d := &Daemon{
		account:    account,
		scratch:    scratch,
		signatures: signatures,
		sockets:    boundaryclient.SocketsOf(uint32(os.Getuid())),
		// The first start copies the whole of Codex into its home.
		bounds: daemonBounds{
			flight:  time.Minute,
			version: 10 * time.Second,
			start:   30 * time.Second,
			drain:   time.Second,
			connect: time.Second,
		},
	}
	d.life, d.end = context.WithCancel(context.Background())
	return d
}

// share waits for the one flight that runs, and begins it where none does. A
// caller that may start does not take from a flight that may not that nothing
// runs: it asks again. The answer says whether there is a server.
func (d *Daemon) share(ctx context.Context, host clientport.CodexHost, starts bool) (codex.Server, bool, error) {
	for {
		if ctx.Err() != nil {
			return codex.Server{}, false, failure(codex.DaemonUnavailable)
		}
		d.mu.Lock()
		if d.life.Err() != nil {
			d.mu.Unlock()
			return codex.Server{}, false, failure(codex.DaemonUnavailable)
		}
		current := d.flight
		if current == nil {
			current = &flight{
				host:   host,
				starts: starts,
				done:   make(chan struct{}),
			}
			d.flight = current
			go d.fly(current)
		}
		d.mu.Unlock()
		select {
		case <-current.done:
		case <-ctx.Done():
			if current.host == host && current.starting.Load() {
				return codex.Server{}, false, failure(codex.DaemonStartUnknown)
			}
			return codex.Server{}, false, failure(codex.DaemonUnavailable)
		}
		if current.host == host && !(current.absent && starts) {
			return current.server, !current.absent && current.err == nil, current.err
		}
	}
}

// Close refuses every later call, ends the flight and the command it runs, and
// waits for the flight until ctx ends. Then what was begun may still run, which
// is domain.ErrUnknown; a later Close waits for the same flight again.
func (d *Daemon) Close(ctx context.Context) error {
	d.mu.Lock()
	d.end()
	current := d.flight
	d.mu.Unlock()
	if current == nil {
		return nil
	}
	select {
	case <-current.done:
	case <-ctx.Done():
		select {
		case <-current.done:
		default:
			return domain.ErrUnknown
		}
	}
	return nil
}

func (d *Daemon) fly(f *flight) {
	ctx, cancel := context.WithTimeout(d.life, d.bounds.flight)
	defer cancel()
	f.server, f.err = d.observe(ctx, f)
	d.mu.Lock()
	d.flight = nil
	d.mu.Unlock()
	close(f.done)
}

var (
	// errCut is a command that did not end by itself: what it did is not known.
	errCut = errors.New("codex daemon command was cut")
	// errExit is a command that ended and said no.
	errExit = errors.New("codex daemon command failed")
	// errRenamed is a command that was not started, because the executable's name
	// no longer has the proven file; errReplaced one during which that happened.
	errRenamed  = errors.New("codex daemon executable was replaced")
	errReplaced = errors.New("codex daemon executable was replaced while it ran")
)

// command runs one daemon command and answers all that it said, on either
// stream. The executable's name has to have the proven file before the command
// and after it. At its bound only the command itself is killed: what it started
// may hold its pipes, which are drained for a moment after its exit and then
// closed.
func (d *Daemon) command(ctx context.Context, host clientport.CodexHost, proven filesystemclient.Stamp, verb string, bound time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	command := exec.CommandContext(ctx, host.Executable, "app-server", "daemon", verb)
	command.Dir = d.scratch
	command.Env = []string{"HOME=" + d.account, "CODEX_HOME=" + host.Home, "PATH=" + boundaryclient.ChildPath, "NO_COLOR=1", "TERM=dumb"}
	said := &kept{}
	command.Stdout, command.Stderr, command.WaitDelay = said, said, d.bounds.drain
	unchanged := func() bool {
		now, err := stamped(host.Executable)
		return err == nil && now == proven
	}
	if !unchanged() {
		return nil, errRenamed
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	err := command.Wait()
	if !unchanged() {
		return nil, errReplaced
	}
	switch state := command.ProcessState; {
	case state != nil && state.Success():
		return said.data, nil
	case ctx.Err() != nil || state == nil || !state.Exited():
		return nil, errCut
	}
	return nil, errors.Join(errExit, err)
}

// kept holds what a command said, up to one byte more than it may say.
type kept struct {
	data []byte
}

func (k *kept) Write(p []byte) (int, error) {
	k.data = append(k.data, p[:min(len(p), codex.DaemonOutput+1-len(k.data))]...)
	return len(p), nil
}
