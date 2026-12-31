package process

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// WatchdogCommand is the closed mode in which the engine's own image runs
// Watchdog. The watchdog supervises one already confined command; it owns no
// admission, policy, journal or public handle registry. The image and this mode
// join the intent seal.
const WatchdogCommand = "shell-watchdog"

type SupervisedPreparer struct {
	mutex    sync.Mutex
	base     *Preparer
	boundary *watchdogBoundary
	selected *watchdogSelected
}

type watchdogSelected struct {
	*Prepared
	policy *Seatbelt
	seal   processdomain.Seal
}

func (s *watchdogSelected) Seal() processdomain.Seal { return s.seal }
func (s *watchdogSelected) MatchesPolicy(snapshot port.AccessSnapshot) bool {
	return s.policy.matchesPolicy(s.command, snapshot)
}

// NewSupervisedPreparer executes nothing. The actual Seatbelt producer, native
// measurement and independent Qualification remain mandatory at Spawn. Root
// supplies a retained backend/execution lifetime, not one MCP response context,
// and the pin of its own running image, which becomes the watchdog.
// No automatic route can select this adapter after another operation is unknown.
func NewSupervisedPreparer(runtimeID string, template Command, policy *Seatbelt, engine ExecutablePin, execution context.Context, clock port.Clock) (*SupervisedPreparer, error) {
	if policy == nil || policy.qualification == nil || execution == nil || execution.Err() != nil ||
		!absolutePolicyPath(engine.Path) || !digestValue(engine.SHA256) {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	base, err := NewPreparer(runtimeID, template, policy, clock)
	if err != nil {
		return nil, err
	}
	return &SupervisedPreparer{base: base, boundary: &watchdogBoundary{policy: policy, engine: engine, execution: execution, clock: clock, measure: measureRetainedLaunch, host: nativeWatchdogHost{}}}, nil
}

func (p *SupervisedPreparer) Scope() client.Scope { return p.base.Scope() }
func (p *SupervisedPreparer) MatchesPolicy(snapshot port.AccessSnapshot) bool {
	return p.base.MatchesPolicy(snapshot)
}
func (p *SupervisedPreparer) Prepare(ctx context.Context, invocation processdomain.Invocation) (client.Selected, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	prepared, err := p.base.Prepare(ctx, invocation)
	if err != nil {
		return nil, err
	}
	native := prepared.(*Prepared)
	for _, value := range append(append([]string(nil), native.command.Args...), native.command.Environment...) {
		if !utf8.ValidString(value) {
			return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
		}
	}
	var platform *RootScopedPlatformSelection
	var platformBinding *PlatformStrategyBinding
	if p.boundary.strategy != nil {
		platform, err = p.boundary.strategy.Select(ctx, p.boundary.policy.selection, native.command)
		if err != nil {
			return nil, err
		}
		binding := platform.Binding()
		platformBinding = &binding
	}
	encoded, err := json.Marshal(struct {
		CommandSHA256, Mode string
		Executable          ExecutablePin
		Platform            *PlatformStrategyBinding `json:",omitempty"`
	}{native.Seal().Digest, WatchdogCommand, p.boundary.engine, platformBinding})
	if err != nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	digest := sha256.Sum256(encoded)
	seal := native.Seal()
	seal.Digest = hex.EncodeToString(digest[:])
	if p.selected != nil {
		if p.selected.seal != seal {
			return nil, &processdomain.NativeFailure{Unknown: true}
		}
		return p.selected, nil
	}
	p.boundary.platform = platform
	native.boundary, native.execution = p.boundary, p.boundary.execution
	p.selected = &watchdogSelected{Prepared: native, policy: p.boundary.policy, seal: seal}
	return p.selected, nil
}

// RetainedHandle is cleanup correlation only, including possible-start unknown.
// It never grants output access, reconstructs a PID or resets the selected Spawn.
func (p *SupervisedPreparer) RetainedHandle() string {
	p.mutex.Lock()
	selected := p.selected
	p.mutex.Unlock()
	if selected == nil {
		return ""
	}
	selected.mutex.Lock()
	defer selected.mutex.Unlock()
	if selected.retained == nil {
		return ""
	}
	return selected.retained.Handle()
}

type watchdogProcess interface {
	// Wait is called exactly once on the retained helper. It is NOT command Wait
	// or group/descendant settlement; command exit comes only from its private IPC.
	Wait() error
}

// Optional native observation of the original helper's group, after its one
// successful Wait. It may query existence only, never signal a reused PGID.
type watchdogGroupObservation interface {
	GroupGone(time.Time) bool
}
type watchdogChannel interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}
type watchdogHost interface {
	Start(context.Context, ExecutablePin, string, func() error) (watchdogProcess, watchdogChannel, error)
}

// Native and CPU hosts use this same final step after helper preflight. The
// original selected owner guard must pass immediately before the one Start.
func startWatchdogHelper(ctx context.Context, check func() error, start func() (watchdogProcess, watchdogChannel, error)) (watchdogProcess, watchdogChannel, error) {
	if ctx == nil || ctx.Err() != nil || check == nil || check() != nil || ctx.Err() != nil {
		return nil, nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	return start()
}

type watchdogBoundary struct {
	releaseCaches func([]string)
	policy        *Seatbelt
	engine        ExecutablePin
	strategy      *RootScopedPlatformStrategy
	platform      *RootScopedPlatformSelection
	execution     context.Context
	clock         port.Clock
	measure       func(context.Context, Command, *confinedLaunch) (launchMeasurement, error)
	host          watchdogHost
}

func (*watchdogBoundary) Start(context.Context, Command, func(context.Context) error, io.Writer, io.Writer) (owned, error) {
	return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy} // Only the original lease can select time.
}
func (b *watchdogBoundary) StartLease(ctx context.Context, command Command, request client.Spawn, stdout, stderr io.Writer) (owned, error) {
	budget := authority.OrdinaryExecutionLifetime
	if b.strategy != nil {
		budget = authority.ProcessExecutionLifetime
	}
	if ctx == nil || ctx.Err() != nil || request.Check == nil || stdout == nil || stderr == nil || b.execution.Err() != nil ||
		!b.clock.Now().Before(request.Deadline) || request.Deadline.After(b.clock.Now().Add(budget)) {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	launch, err := selectedLaunch(b.policy, command)
	if err != nil {
		return nil, err
	}
	id, err := nativeCommandDigest(command) // Immutable invocation on its exact private channel.
	if err != nil {
		return nil, &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
	}
	bounded, cancel := context.WithDeadline(b.execution, request.Deadline)
	if b.strategy != nil {
		qualification, err := b.platform.BindInvocation(bounded, command, launch.command, request.Deadline)
		if err != nil {
			cancel()
			return nil, err
		}
		launch.qualification = qualification
	}
	measurement, err := b.measure(bounded, copyCommand(command), launch)
	if measurement != nil {
		defer measurement.Close()
	}
	if err != nil || measurement == nil {
		cancel()
		return nil, refusalAt(err, processdomain.RefusalDirectoryPolicy)
	}
	if err := launch.qualification.Qualify(bounded, copyCommand(launch.command)); err != nil {
		cancel()
		return nil, refusalAt(err, processdomain.RefusalConfinementPolicy)
	}
	return b.supervise(ctx, bounded, cancel, command, request, stdout, stderr, watchdogLaunch{
		kind: "prepare", id: id, executable: launch.command.Executable, args: launch.command.Args, supervised: b.policy.selection.FilePolicy == authority.RootScopedFiles,
		recheck: func() bool {
			return measurement.Recheck(bounded) == nil && launch.qualification.Qualify(bounded, copyCommand(launch.command)) == nil
		},
	})
}

type watchdogLaunch struct {
	kind, id, executable string
	args                 []string
	supervised           bool
	recheck              func() bool
}

// supervise owns the one helper and the final authority checks in both modes.
func (b *watchdogBoundary) supervise(ctx, bounded context.Context, cancel context.CancelFunc, command Command, request client.Spawn, stdout, stderr io.Writer, launch watchdogLaunch) (owned, error) {
	id := launch.id
	check := func() error {
		if ctx.Err() != nil || bounded.Err() != nil || !b.clock.Now().Before(request.Deadline) || request.Check(bounded) != nil {
			return &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
		}
		if ctx.Err() != nil || bounded.Err() != nil || !b.clock.Now().Before(request.Deadline) {
			return &processdomain.NativeFailure{Reason: processdomain.RefusalAdmissionPolicy}
		}
		return nil
	}
	if err := check(); err != nil {
		cancel()
		return nil, err
	}
	helper, channel, startErr := b.host.Start(bounded, b.engine, command.Cwd, check)
	if helper == nil {
		cancel()
		if channel != nil {
			channel.Close()
		}
		var failure *processdomain.NativeFailure
		if errors.As(startErr, &failure) && !failure.Unknown {
			return nil, failure // Known preflight refusal, before helper Start.
		}
		return nil, &processdomain.NativeFailure{Unknown: true}
	}
	child := newWatchdogChild(helper, channel, request.Deadline, b.clock, stdout, stderr)
	if writer, ok := stdout.(streamWriter); ok && launch.supervised {
		writer.child.mutex.Lock()
		writer.child.supervisor = processdomain.SupervisorRunning
		writer.child.mutex.Unlock()
	}
	child.cancel = cancel
	if startErr != nil || channel == nil {
		child.fence()
		close(child.done) // No receiver was started on this possible-start failure.
		return child, &processdomain.NativeFailure{Unknown: true}
	}
	child.id = id
	child.full = launch.kind == fullPrepare || launch.kind == openPrepare
	go child.receive()
	go func() {
		select {
		case <-bounded.Done():
			// Wait releases its context only after the original receiver ended.
			// Do not turn that ordinary resource close into a late IPC failure.
			select {
			case <-child.done:
				return
			default:
			}
			child.fence() // Closing this exact IPC requests the helper's one stop.
		case <-child.done:
		}
	}()
	prepare := watchdogPrepare{Type: launch.kind, ID: id, Executable: launch.executable, Args: launch.args, Cwd: command.Cwd,
		Environment: map[string]string{}, Stdin: base64.StdEncoding.EncodeToString(command.Input), Deadline: request.Deadline.UnixMilli()}
	for _, entry := range command.Environment {
		name, value, _ := strings.Cut(entry, "=")
		prepare.Environment[name] = value
	}
	// Drain owns the pending request until the ready handoff. Closing this
	// channel interrupts a blocked write as well as a missing acknowledgement.
	disarm := context.AfterFunc(ctx, child.fence)
	failed := child.send(bounded, prepare) != nil || child.await(bounded, child.prepared) != nil ||
		launch.recheck != nil && !launch.recheck() || check() != nil ||
		child.send(bounded, watchdogControl{Type: "start", ID: id}) != nil || child.await(bounded, child.ready) != nil
	if !disarm() || failed || ctx.Err() != nil {
		child.fence()
		return child, &processdomain.NativeFailure{Unknown: true}
	}
	// Only a known start can release scratch caches. Wait still has to
	// establish a settled supervisor and the disappearance of its group.
	if writer, ok := stdout.(streamWriter); ok && launch.supervised && b.releaseCaches != nil {
		release, environment := b.releaseCaches, command.Environment
		writer.child.mutex.Lock()
		writer.child.releaseCaches = func() { release(environment) }
		writer.child.mutex.Unlock()
	}
	return child, nil
}

var _ client.InvocationPreparer = (*SupervisedPreparer)(nil)
var _ client.PolicyBound = (*SupervisedPreparer)(nil)
var _ client.Selected = (*watchdogSelected)(nil)
var _ client.PolicyBound = (*watchdogSelected)(nil)
var _ leaseBoundary = (*watchdogBoundary)(nil)

// NewRootScopedSupervisedPreparer joins the explicitly qualified platform to the
// existing reservation, measurement and watchdog owners. It dispatches nothing.
// Boot must authenticate the support descriptor before constructing strategy;
// this constructor supplies neither a release qualification nor product wiring.
func NewRootScopedSupervisedPreparer(runtimeID string, template Command, selection SeatbeltSelection, strategy *RootScopedPlatformStrategy, execution context.Context, clock port.Clock, releaseCaches func([]string)) (*SupervisedPreparer, error) {
	if strategy == nil || strategy.frozen == nil || selection.FilePolicy != authority.RootScopedFiles {
		return nil, &processdomain.NativeFailure{}
	}
	selection, err := strategy.selectMountBoundaries(execution, selection, template)
	if err != nil {
		return nil, err
	}
	policy, err := NewSeatbelt(selection, platformPendingQualification{})
	if err != nil {
		return nil, err
	}
	// The producer owns the explicit environment. An omitted template selects
	// that environment; a supplied template must match it exactly. Neither path
	// inherits host variables or lets boot duplicate the confinement policy.
	environment := policy.Environment(template.Write)
	if template.Environment != nil && !slices.Equal(template.Environment, environment) {
		return nil, &processdomain.NativeFailure{}
	}
	template.Environment = environment
	preparer, err := NewSupervisedPreparer(runtimeID, template, policy, strategy.frozen.descriptor.Backend, execution, clock)
	if err != nil {
		return nil, err
	}
	preparer.boundary.strategy = strategy
	preparer.boundary.releaseCaches = releaseCaches
	return preparer, nil
}

// The selection-time marker can never admit a native launch. Only the original
// StartLease binds a real invocation qualification to its immutable deadline.
type platformPendingQualification struct{}

func (platformPendingQualification) Qualify(context.Context, Command) error {
	return &processdomain.NativeFailure{}
}
