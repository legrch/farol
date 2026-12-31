// Package process owns a real Go child and bounded retained output. It never
// reconstructs a PID/PGID from disk or signals an unanchored numeric group.
// Root Wait alone is not cleanup proof; the watchdog's retained group may be
// queried read-only after Wait. Escaped descendants remain a separate fact.
// Native qualification and product activation remain separate gates.
package process

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Command is a trusted composition input, NOT a request DTO. Its caller owns
// selected executable/confinement policy and physical root approval. Environment
// is explicit and never inherited. Output/journal values never include Command.
type Command struct {
	KeepStdinOpen                                        bool `json:",omitempty"`
	WorkspaceID, Root, Cwd, Executable, ExecutableSHA256 string
	RootIdentity                                         authority.RootIdentity
	Args, Environment                                    []string
	Input                                                []byte
	Write                                                bool
	Binding                                              *InvocationBinding  `json:",omitempty"`
	Confinement                                          *ConfinementBinding `json:",omitempty"`
}

// Qualification is the native policy producer selected by trusted boot. It must
// attest effective confinement of THIS immutable command (including credentials,
// network, filesystem and Git policy); a boolean/cache/request claim is not an
// implementation. Qualify is read-only current mechanism/plan evidence inspection;
// it must not dispatch this command, run a probe or reissue an uncertain operation.
// There is no default evidence producer. Native Start additionally requires the
// sealed Seatbelt producer and applies that policy at the one start attempt.
type Qualification interface {
	Qualify(context.Context, Command) error
}

type timer interface{ Stop() bool }
type schedule func(time.Duration, func()) timer
type exit struct {
	Code             *int
	Signal           int
	Waited, Drained  bool
	supervisorExited bool
	groupGone        bool
}
type owned interface {
	Wait() (exit, error)
	Kill() error
}
type boundary interface {
	Start(context.Context, Command, func(context.Context) error, io.Writer, io.Writer) (owned, error)
}
type leaseBoundary interface {
	StartLease(context.Context, Command, client.Spawn, io.Writer, io.Writer) (owned, error)
}

type Prepared struct {
	mutex     sync.Mutex
	command   Command
	seal      processdomain.Seal
	boundary  boundary
	clock     port.Clock
	schedule  schedule
	attempted bool
	execution context.Context
	retained  *Child
}

var _ client.Prepared = (*Prepared)(nil)

// New constructs no OS process. The real os/exec boundary is used only by Spawn;
// its required native qualification remains fail closed when unavailable.
func New(command Command, qualification Qualification, clock port.Clock) (*Prepared, error) {
	if qualification == nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	if selected, ok := qualification.(*Seatbelt); ok {
		if selected == nil {
			return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
		}
		var err error
		command, err = selected.bind(command)
		if err != nil {
			return nil, err
		}
	}
	return newPrepared(command, nativeBoundary{qualification}, clock, func(d time.Duration, f func()) timer { return time.AfterFunc(d, f) })
}
func copyCommand(c Command) Command {
	c.Args = append([]string(nil), c.Args...)
	c.Environment = append([]string{}, c.Environment...)
	c.Input = append([]byte(nil), c.Input...)
	if c.Binding != nil {
		binding := *c.Binding
		c.Binding = &binding
	}
	if c.Confinement != nil {
		binding := *c.Confinement
		c.Confinement = &binding
	}
	return c
}
func nativeCommandDigest(command Command) (string, error) {
	encoded, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
func newPrepared(command Command, native boundary, clock port.Clock, scheduler schedule) (*Prepared, error) {
	if native == nil || clock == nil || scheduler == nil || !validCommand(command) {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	command = copyCommand(command)
	encoded, err := json.Marshal(command)
	if err != nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	digest := sha256.Sum256(encoded)
	seal := processdomain.Seal{Digest: hex.EncodeToString(digest[:]), WorkspaceID: command.WorkspaceID, Root: command.Root, Cwd: command.Cwd, RootIdentity: command.RootIdentity, Write: command.Write}
	return &Prepared{command: command, seal: seal, boundary: native, clock: clock, schedule: scheduler}, nil
}

// The limits of a caller's own command.
const (
	commandArguments = processdomain.MaximumArguments
	commandTextBytes = processdomain.MaximumArgumentBytes
)

// The limits of the same command inside sandbox-exec. The profile and its path
// parameters are arguments too, and they grow with the approved folders and the
// depth of their paths: they must not use up the caller's own limits. Both stay
// below the megabyte that macOS allows one start.
const (
	wrappedArguments = 4096
	wrappedTextBytes = 512 * 1024
)

func validCommand(c Command) bool {
	return boundedCommand(c, false)
}

func validWrappedCommand(c Command) bool {
	return boundedCommand(c, true)
}

func boundedCommand(c Command, wrapped bool) bool {
	// The wrapper has a single combined limit. Before wrapping, the script
	// and the environment each have their own budget.
	arguments, text := commandArguments, watchdogVariableBytes
	if wrapped {
		arguments, text = wrappedArguments, wrappedTextBytes
	} else if !processdomain.ValidArguments(c.Args) {
		return false
	}
	plain := func(v string) bool {
		return filepath.IsAbs(v) && filepath.Clean(v) == v && len(v) <= 4096 && !strings.ContainsRune(v, 0)
	}
	if c.KeepStdinOpen || c.WorkspaceID == "" || !plain(c.Root) || !plain(c.Cwd) || !plain(c.Executable) || !(c.Cwd == c.Root || strings.HasPrefix(c.Cwd, strings.TrimSuffix(c.Root, "/")+"/")) || c.RootIdentity.Device == "" || c.RootIdentity.Inode == "" || len(c.Args) > arguments || len(c.Environment) > 64 || len(c.Input) > 1024*1024 {
		return false
	}
	if c.Binding != nil && (!bindingID(c.Binding.RuntimeID) || !bindingID(c.Binding.SessionID) || !bindingID(c.Binding.ModelID) || !bindingID(c.Binding.AdmissionID)) {
		return false
	}
	raw, err := hex.DecodeString(c.ExecutableSHA256)
	if err != nil || len(raw) != sha256.Size || strings.ToLower(c.ExecutableSHA256) != c.ExecutableSHA256 {
		return false
	}
	bytes := 0
	for _, arg := range c.Args {
		if strings.ContainsRune(arg, 0) {
			return false
		}
		if wrapped {
			bytes += len(arg)
		}
	}
	names := map[string]bool{}
	for _, entry := range c.Environment {
		name, _, found := strings.Cut(entry, "=")
		if !found || name == "" || names[name] || strings.ContainsRune(entry, 0) {
			return false
		}
		for i, ch := range name {
			if !(ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch == '_' || i > 0 && ch >= '0' && ch <= '9') {
				return false
			}
		}
		names[name] = true
		bytes += len(entry)
	}
	return bytes <= text
}
func (p *Prepared) Seal() processdomain.Seal { return p.seal }
func (p *Prepared) Spawn(ctx context.Context, request client.Spawn) (client.Child, error) {
	p.mutex.Lock()
	if p.attempted {
		p.mutex.Unlock()
		return nil, &processdomain.NativeFailure{Unknown: true}
	}
	p.attempted = true
	p.mutex.Unlock()
	if ctx == nil || ctx.Err() != nil || request.Check == nil || !p.clock.Now().Before(request.Deadline) {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	child := &Child{full: p.seal.Full, handle: "process-" + hex.EncodeToString(raw[:]), root: processdomain.RootRunning, group: processdomain.CleanupPending, descendants: processdomain.CleanupPending, done: make(chan struct{})}
	execution := ctx
	if p.execution != nil {
		execution = p.execution
	}
	var root owned
	var err error
	if leased, ok := p.boundary.(leaseBoundary); ok {
		root, err = leased.StartLease(ctx, copyCommand(p.command), request, streamWriter{child, false}, streamWriter{child, true})
	} else {
		root, err = p.boundary.Start(ctx, copyCommand(p.command), request.Check, streamWriter{child, false}, streamWriter{child, true})
	}
	if root != nil {
		p.mutex.Lock()
		p.retained = child
		p.mutex.Unlock()
	}
	if root == nil {
		var native *processdomain.NativeFailure
		if errors.As(err, &native) {
			return nil, native
		}
		return nil, &processdomain.NativeFailure{Unknown: true}
	}
	startErr := err
	child.mutex.Lock()
	child.process = root
	limit := child.outputLimit
	child.mutex.Unlock()
	go child.wait()
	deadline := p.schedule(request.Deadline.Sub(p.clock.Now()), func() { child.stop(true) })
	child.mutex.Lock()
	child.deadline = deadline
	finished := child.finished
	child.mutex.Unlock()
	if finished && deadline != nil {
		deadline.Stop()
	}
	// Cancellation of the selected execution owner is a stop REQUEST only.
	// The legacy direct boundary still uses its caller as that owner.
	go func() {
		select {
		case <-execution.Done():
			child.stop(false)
		case <-child.done:
		}
	}()
	child.watchCurrent(execution, request.Check, p.schedule, func() bool { return !p.clock.Now().Before(request.Deadline) })
	if limit {
		child.stop(false)
	}
	if startErr != nil {
		// The exact possible-start resource remains retained and owns wait/stop.
		// It cannot become a successful Start or another spawn on observation.
		child.stop(false)
		return nil, &processdomain.NativeFailure{Unknown: true}
	}
	return child, nil
}

// A refusal/unknown owner observation stops this watch permanently. Cleanup is
// one signal request on the already owned child, never another dispatch/renewal.
func (c *Child) watchCurrent(ctx context.Context, check func(context.Context) error, scheduler schedule, expired func() bool) {
	c.mutex.Lock()
	done := c.finished || c.signalAttempted
	c.mutex.Unlock()
	if done {
		return
	}
	watch := scheduler(100*time.Millisecond, func() {
		c.mutex.Lock()
		done := c.finished || c.signalAttempted
		c.mutex.Unlock()
		if done {
			return
		}
		if check(ctx) != nil {
			c.mutex.Lock()
			c.authorityLost = true
			c.mutex.Unlock()
			// The current check can observe original expiry before its timer runs.
			// Attribute this first stop without changing any later joining reason.
			c.stop(expired())
			return
		}
		c.watchCurrent(ctx, check, scheduler, expired)
	})
	c.mutex.Lock()
	c.watch = watch
	done = c.finished || c.signalAttempted
	c.mutex.Unlock()
	if done && watch != nil {
		watch.Stop()
	}
}

// refusalAt classifies a check that previously returned a generic native refusal.
// Preserve that public code even for a nested filesystem mismatch; direct
// FilesystemUnsupported results still retain their separate code at boundary().
// Unknown effects dominate. A future nonempty reason is never guessed.
func refusalAt(err error, stage processdomain.NativeRefusalReason) error {
	var native *processdomain.NativeFailure
	if errors.As(err, &native) && native != nil {
		if native.Unknown {
			return native
		}
		if native.FilesystemUnsupported {
			return &processdomain.NativeFailure{Reason: processdomain.RefusalFilesystemPolicy}
		}
		if native.Reason != "" {
			return &processdomain.NativeFailure{Reason: processdomain.ParseNativeRefusalReason(string(native.Reason))}
		}
	}
	return &processdomain.NativeFailure{Reason: processdomain.ParseNativeRefusalReason(string(stage))}
}
