//go:build darwin || linux

package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Daemon asks Codex about the shared server of an account and to start it. The
// server is Codex's: all that ends with Daemon is the command it ran itself.
type Daemon struct {
	account, scratch string
	signatures       client.Signatures
	sockets          controlSockets
	bounds           daemonBounds
	// life ends with Close, and every flight with it.
	life   context.Context
	end    context.CancelFunc
	mu     sync.Mutex
	flight *flight
	// digest of the managed executable that was last read and found signed. Only a
	// flight uses it.
	digest struct {
		stamp gitMetadataStamp
		value string
	}
}

type daemonBounds struct{ flight, version, start, drain, connect time.Duration }

// flight is one observation, which every caller that asks during it shares.
type flight struct {
	host client.CodexHost
	// starts says that this flight may start the server.
	starts bool
	done   chan struct{}
	// starting is set before the start command: from then on a caller that does
	// not see the end of the flight does not know whether a server was started.
	starting atomic.Bool
	server   domain.Server
	// absent is a look that found that nothing runs, in a flight that may not
	// start: it has neither a server nor an error.
	absent bool
	err    error
}

var _ client.CodexDaemon = (*Daemon)(nil)

// chatGPTEntry is the digest of the script that OpenAI's ChatGPT.app installs as bin/codex of a release.
const chatGPTEntry = "50ab38ba21d0d9f8346f32f41848382f15b556190f3c7a07e885a4fb73e379c8"

// NewDaemon is inert. account is the home of the user, and scratch a private
// folder in which the commands run.
func NewDaemon(account, scratch string, signatures client.Signatures) *Daemon {
	d := &Daemon{account: account, scratch: scratch, signatures: signatures, sockets: socketsOf(uint32(os.Getuid())),
		// The first start copies the whole of Codex into its home.
		bounds: daemonBounds{flight: time.Minute, version: 10 * time.Second, start: 30 * time.Second, drain: time.Second, connect: time.Second}}
	d.life, d.end = context.WithCancel(context.Background())
	return d
}

// Ensure observes anew on every call. A caller that leaves ends only its own
// waiting, and one whose context has ended begins and joins nothing.
func (d *Daemon) Ensure(ctx context.Context, host client.CodexHost) (domain.Server, error) {
	server, _, err := d.share(ctx, host, true)
	return server, err
}

// Find is Ensure without a start. Without a server it answers false.
func (d *Daemon) Find(ctx context.Context, host client.CodexHost) (domain.Server, bool, error) {
	return d.share(ctx, host, false)
}

// share waits for the one flight that runs, and begins it where none does. A
// caller that may start does not take from a flight that may not that nothing
// runs: it asks again. The answer says whether there is a server.
func (d *Daemon) share(ctx context.Context, host client.CodexHost, starts bool) (domain.Server, bool, error) {
	for {
		if ctx.Err() != nil {
			return domain.Server{}, false, failure(domain.DaemonUnavailable)
		}
		d.mu.Lock()
		if d.life.Err() != nil {
			d.mu.Unlock()
			return domain.Server{}, false, failure(domain.DaemonUnavailable)
		}
		current := d.flight
		if current == nil {
			current = &flight{host: host, starts: starts, done: make(chan struct{})}
			d.flight = current
			go d.fly(current)
		}
		d.mu.Unlock()
		select {
		case <-current.done:
		case <-ctx.Done():
			if current.host == host && current.starting.Load() {
				return domain.Server{}, false, failure(domain.DaemonStartUnknown)
			}
			return domain.Server{}, false, failure(domain.DaemonUnavailable)
		}
		if current.host == host && !(current.absent && starts) {
			return current.server, !current.absent && current.err == nil, current.err
		}
	}
}

// Close refuses every later call, ends the flight and the command it runs, and
// waits for the flight until ctx ends. Then what was begun may still run, which
// is task.ErrUnknown; a later Close waits for the same flight again.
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
			return task.ErrUnknown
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

// sight is what one look found of the server.
type sight int

const (
	unsure sight = iota
	runs
	absent
)

// standing is what the names of the server lead to now. A part is zero where its
// name leads to nothing that is admitted.
type standing struct {
	socket  controlSocket
	managed string
}

func (d *Daemon) standing(home string) standing {
	var now standing
	now.socket, _ = d.sockets.find(domain.ControlSocket(home))
	now.managed, _ = filepath.EvalSymlinks(domain.DaemonManaged(home))
	return now
}

// observe looks first and starts only on evidence that nothing runs, so a start
// whose end was not seen is never followed by another on a guess. The next call
// looks again, and may start once that look finds nothing: Codex holds a startup
// lock, so this leaves one server even where the former start still runs.
func (d *Daemon) observe(ctx context.Context, f *flight) (domain.Server, error) {
	refuse := func(code string) (domain.Server, error) { return domain.Server{}, failure(code) }
	host := f.host
	if !canonical(d.account) || !canonical(host.Home) {
		return refuse(domain.DaemonUnavailable)
	}
	proven, err := executable(ctx, host)
	if err != nil {
		return refuse(unproven(ctx))
	}
	if private(d.scratch) != nil {
		return refuse(domain.DaemonUnavailable)
	}
	found, server, err := d.look(ctx, host, proven)
	if found != absent {
		return server, err
	}
	if !f.starts {
		f.absent = true
		return domain.Server{}, nil
	}
	f.starting.Store(true)
	said, err := d.command(ctx, host, proven, "start", d.bounds.start)
	switch {
	case errors.Is(err, errRenamed):
		return refuse(domain.DaemonIdentityMismatch)
	case errors.Is(err, errReplaced), errors.Is(err, errCut):
		return refuse(domain.DaemonStartUnknown)
	case err != nil:
		return refuse(domain.DaemonUnavailable)
	}
	// The answer of start is only a sign that it ran: what is proven is what the
	// same look finds afterwards.
	answer, read := domain.ReadDaemon(said)
	switch {
	case read && answer.Stopped():
		return refuse(domain.DaemonUnavailable)
	case !read || !answer.Running():
		return refuse(domain.DaemonStartUnknown)
	}
	found, server, err = d.look(ctx, host, proven)
	if found == absent {
		return refuse(domain.DaemonUnavailable)
	}
	return server, err
}

// look asks Codex once, and proves what it says where that is a running server.
// The server's names have to lead to the same before the question and after the
// proof: otherwise what was proven is not one server, and the caller may ask
// again. The error is why there is no server, unless it is absent.
func (d *Daemon) look(ctx context.Context, host client.CodexHost, proven gitMetadataStamp) (sight, domain.Server, error) {
	refuse := func(code string) (sight, domain.Server, error) { return unsure, domain.Server{}, failure(code) }
	before := d.standing(host.Home)
	said, err := d.command(ctx, host, proven, "version", d.bounds.version)
	switch {
	case errors.Is(err, errRenamed), errors.Is(err, errReplaced):
		return refuse(domain.DaemonIdentityMismatch)
	case errors.Is(err, errExit):
		// Codex's words for it are not read: Farol looks itself.
		if d.sockets.silent(ctx, domain.ControlSocket(host.Home), d.bounds.connect) {
			return absent, domain.Server{}, nil
		}
		return refuse(domain.DaemonStartUnknown)
	case errors.Is(err, errCut):
		return refuse(domain.DaemonStartUnknown)
	case err != nil:
		return refuse(domain.DaemonUnavailable)
	}
	answer, read := domain.ReadDaemon(said)
	switch {
	case read && answer.Stopped():
		return absent, domain.Server{}, nil
	case !read || !answer.Running():
		return refuse(domain.DaemonStartUnknown)
	}
	server, err := d.prove(ctx, host.Home, answer)
	if d.standing(host.Home) != before {
		return refuse(domain.DaemonUnavailable)
	}
	return runs, server, err
}

// command runs one daemon command and answers all that it said, on either
// stream. The executable's name has to have the proven file before the command
// and after it. At its bound only the command itself is killed: what it started
// may hold its pipes, which are drained for a moment after its exit and then
// closed.
func (d *Daemon) command(ctx context.Context, host client.CodexHost, proven gitMetadataStamp, verb string, bound time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	command := exec.CommandContext(ctx, host.Executable, "app-server", "daemon", verb)
	command.Dir = d.scratch
	command.Env = []string{"HOME=" + d.account, "CODEX_HOME=" + host.Home, "PATH=" + childPath, "NO_COLOR=1", "TERM=dumb"}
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
type kept struct{ data []byte }

func (k *kept) Write(p []byte) (int, error) {
	k.data = append(k.data, p[:min(len(p), domain.DaemonOutput+1-len(k.data))]...)
	return len(p), nil
}

// prove measures what the answer names: the socket of this user, and behind the
// managed name an executable of the package folder that OpenAI signed, which is
// the managed file or the program that its known entry script runs.
func (d *Daemon) prove(ctx context.Context, home string, answer domain.DaemonAnswer) (domain.Server, error) {
	mismatch := failure(domain.DaemonIdentityMismatch)
	server, admitted := answer.Judge(home)
	if !admitted {
		return domain.Server{}, mismatch
	}
	owner := uint32(os.Getuid())
	socket, err := d.sockets.find(server.Socket)
	if err != nil {
		return domain.Server{}, mismatch
	}
	server.ServerIdentity = socket.server()
	// Codex names its current release through a link; what it leads to counts.
	managed, err := filepath.EvalSymlinks(server.ManagedPath)
	if err != nil || !strings.HasPrefix(managed, domain.DaemonPackage(home)+"/") {
		return domain.Server{}, mismatch
	}
	// admit is the stamp of a file that only this user may have written.
	admit := func(path string) (gitMetadataStamp, bool) {
		info, file, err := metadata(path)
		if err != nil || !info.Mode().IsRegular() || file.Uid != owner || info.Mode().Perm()&0o022 != 0 || info.Size() <= 0 {
			return gitMetadataStamp{}, false
		}
		stamp, err := stamped(path)
		return stamp, err == nil
	}
	entry, admitted := admit(managed)
	if !admitted {
		return domain.Server{}, mismatch
	}
	program, err := serverProgram(ctx, home, managed, entry)
	if err != nil {
		return domain.Server{}, failure(unproven(ctx))
	}
	stamp, admitted := admit(program)
	if !admitted {
		return domain.Server{}, mismatch
	}
	digest, err := d.proven(ctx, program, stamp)
	if err != nil {
		return domain.Server{}, err
	}
	if after, err := stamped(program); err != nil || after != stamp {
		return domain.Server{}, mismatch
	}
	if after, err := stamped(managed); err != nil || after != entry {
		return domain.Server{}, mismatch
	}
	server.ManagedPath, server.ManagedDigest = program, digest
	return server, nil
}

// serverProgram is the file to prove as the server: the managed file itself, or,
// where that is exactly the entry script of ChatGPT.app at bin/codex of a
// release, the program of that release which the script runs.
func serverProgram(ctx context.Context, home, managed string, stamp gitMetadataStamp) (string, error) {
	release := filepath.Dir(filepath.Dir(managed))
	if managed != release+"/bin/codex" || filepath.Dir(release) != domain.DaemonPackage(home)+"/releases" || stamp.size > 4<<10 {
		return managed, nil
	}
	value, err := measured(ctx, managed, stamp)
	if err != nil || value != chatGPTEntry {
		return managed, err
	}
	return release + "/CodexCLI.app/Contents/MacOS/codex", nil
}

// unproven says why a file could not be proven: the flight's time ran out, or it
// is not the file.
func unproven(ctx context.Context) string {
	if ctx.Err() != nil {
		return domain.DaemonUnavailable
	}
	return domain.DaemonIdentityMismatch
}

// proven is the digest of the file with that stamp, once OpenAI's signature on it
// was verified. Both are kept only of a file that had settled before either was
// asked, as a boundary keeps its measurement.
func (d *Daemon) proven(ctx context.Context, path string, stamp gitMetadataStamp) (string, error) {
	if d.digest.value != "" && d.digest.stamp == stamp {
		return d.digest.value, nil
	}
	began := time.Now()
	inspection := d.signatures.Inspect(ctx, path)
	if inspection.Unfinished {
		return "", failure(domain.DaemonUnavailable)
	}
	if domain.Classify(inspection) != domain.SignedByOpenAI {
		return "", failure(domain.DaemonIdentityMismatch)
	}
	value, err := measured(ctx, path, stamp)
	if err != nil {
		return "", failure(unproven(ctx))
	}
	if began.Sub(time.Unix(stamp.changed.Unix())) > settled {
		d.digest.stamp, d.digest.value = stamp, value
	}
	return value, nil
}

// measured is the digest of the file with that stamp.
func measured(ctx context.Context, path string, stamp gitMetadataStamp) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	same := func() bool {
		var opened unix.Stat_t
		return unix.Fstat(int(file.Fd()), &opened) == nil && gitMetadataIdentity(opened) == stamp
	}
	if !same() {
		return "", task.ErrIdentity
	}
	sum := sha256.New()
	buffer := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buffer)
		_, _ = sum.Write(buffer[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if !same() {
		return "", task.ErrIdentity
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
