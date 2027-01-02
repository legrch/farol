// Package confinement prepares and owns the commands of the Linux route: it
// turns one approval into the plan of pkg/fence and keeps the one child that
// runs under it. The names, states and answers are those of infra/clients/process. That
// package owns the macOS route, and its platform record pins its exact list of
// files, so this route lives beside it.
package confinement

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/pkg/fence"
)

// Config is trusted composition input: the measured host and the lifetime that
// owns the commands.
type Config struct {
	RuntimeID string
	System    fence.System
	Lifetime  context.Context
	Clock     clock.Clock
}

// New prepares one command and starts nothing. The approval, scopes and
// exclusions decide as in the Seatbelt compiler; what Landlock cannot express
// is refused instead of being left out.
func New(ctx context.Context, config Config, command processclient.Command, selection processclient.SeatbeltSelection, invocation process.Invocation) (clientport.Prepared, error) {
	return prepare(ctx, config, command, selection, invocation, processclient.LiveRootIdentity)
}

// discard removes the private directory of a start that ran nothing. A directory
// that holds anything stays, and so does one whose start is unknown.
func discard(scratch string, err error) {
	var native *domain.NativeFailure
	if errors.As(err, &native) && native.Unknown || !privateDirectory(scratch) {
		return
	}
	_ = os.Remove(scratch)
}

func prepare(ctx context.Context, config Config, command processclient.Command, selection processclient.SeatbeltSelection, invocation process.Invocation, identity func(string) (authority.RootIdentity, error)) (selected clientport.Prepared, err error) {
	defer func() {
		if err != nil {
			discard(selection.Scratch, err)
		}
	}()
	if ctx == nil || ctx.Err() != nil || config.Lifetime == nil || config.Lifetime.Err() != nil || config.Clock == nil ||
		invocation.RuntimeID != config.RuntimeID || selection.RuntimeID != config.RuntimeID || command.Environment != nil || command.Confinement != nil {
		return nil, refused(fence.Admission)
	}
	invocation = invocation.Clone()
	command.Args, command.Input = invocation.Arguments, invocation.Input
	command.Binding = &processclient.InvocationBinding{
		RuntimeID:   invocation.RuntimeID,
		SessionID:   invocation.SessionID,
		ModelID:     invocation.ModelID,
		AdmissionID: invocation.AdmissionID,
	}
	p := &policy{
		config:     config,
		selection:  selection,
		identities: map[string]authority.RootIdentity{},
	}
	command.Environment = p.environment(command.Write)
	if !validCommand(command) {
		return nil, refused(fence.Admission)
	}
	// Each directory is measured once, here. The plan and every later
	// comparison carry that object, so another one at its path is refused.
	scopes, err := scopesOf(selection, command.Write)
	if err != nil {
		return nil, err
	}
	for _, scope := range scopes {
		measured, err := identity(scope.path)
		if err != nil || scope.path == command.Root && measured != command.RootIdentity {
			return nil, refused(fence.Workspace)
		}
		p.identities[scope.path] = measured
	}
	_, profile, err := p.compile(selection.Snapshot, command)
	if err != nil {
		return nil, err
	}
	command.Confinement = &processclient.ConfinementBinding{
		ProfileSHA256:   profile,
		MechanismSHA256: config.System.Engine.SHA256,
	}
	encoded, err := json.Marshal(command)
	if err != nil {
		return nil, refused(fence.Admission)
	}
	seal := process.Seal{
		Digest:       digest.Of(encoded),
		WorkspaceID:  command.WorkspaceID,
		Root:         command.Root,
		Cwd:          command.Cwd,
		RootIdentity: command.RootIdentity,
		Write:        command.Write,
	}
	return &prepared{
		policy:     p,
		command:    command,
		invocation: invocation,
		seal:       seal,
		start:      startFence,
		tools:      fence.Tools,
	}, nil
}

type prepared struct {
	policy     *policy
	command    processclient.Command
	invocation process.Invocation
	seal       process.Seal
	// start and tools are the fence's own, except in portable tests.
	start func(context.Context, fence.Launch) (fencedProcess, error)
	tools func(context.Context) ([]fence.Pin, error)

	mutex     sync.Mutex
	attempted bool
}

var _ clientport.Prepared = (*prepared)(nil)
var _ clientport.PolicyBound = (*prepared)(nil)

func (p *prepared) Seal() process.Seal { return p.seal }

// MatchesPolicy recompiles the plan from the current snapshot without IO.
func (p *prepared) MatchesPolicy(snapshot authority.Snapshot) bool {
	return p.policy.matches(p.command, snapshot)
}

func (p *prepared) attempt() bool {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	first := !p.attempted
	p.attempted = true
	return first
}

// Spawn is the one start attempt.
func (p *prepared) Spawn(ctx context.Context, request clientport.Spawn) (clientport.Child, error) {
	if !p.attempt() {
		return nil, unknown()
	}
	started, err := p.spawn(ctx, request)
	if err != nil {
		discard(p.policy.selection.Scratch, err)
		return nil, err
	}
	return started, nil
}

func (p *prepared) spawn(ctx context.Context, request clientport.Spawn) (clientport.Child, error) {
	now, lifetime := p.policy.config.Clock, p.policy.config.Lifetime
	left := request.Deadline.Sub(now.Now())
	if ctx == nil || ctx.Err() != nil || lifetime.Err() != nil || request.Check == nil || left <= 0 || left > authority.ProcessExecutionLifetime {
		return nil, refused(fence.Admission)
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, refused(fence.Admission)
	}
	plan, profile, err := p.policy.compile(p.policy.selection.Snapshot, p.command)
	if err != nil {
		return nil, err
	}
	if profile != p.command.Confinement.ProfileSHA256 {
		return nil, refused(fence.Confined)
	}
	// Both the caller and the lifetime end the start; only the lifetime and
	// the deadline end the command.
	bounded, cancel := context.WithTimeout(ctx, left)
	defer cancel()
	defer context.AfterFunc(lifetime, cancel)()
	if !p.policy.measured(bounded, p.tools) {
		return nil, refused(fence.Executable)
	}
	// The child's own timer is the deadline. This one ends the command when
	// the engine is stuck.
	plan.Budget = left + 2*time.Second
	c := newChild("process-"+hex.EncodeToString(raw[:]), plan.Scratch.Path)
	expected := p.policy.selection.ScratchIdentity
	c.remove = func(path string) error {
		current, err := processclient.LiveRootIdentity(path)
		if err != nil || current != expected {
			return os.ErrInvalid
		}
		return os.RemoveAll(path)
	}
	running, err := p.start(bounded, fence.Launch{
		Plan:   plan,
		Input:  p.invocation.Input,
		Stdout: output{c, false},
		Stderr: output{c, true},
		Check: func() error {
			if !now.Now().Before(request.Deadline) {
				return context.DeadlineExceeded
			}
			return request.Check(bounded)
		},
	})
	if running == nil {
		var refusal *fence.Refusal
		if errors.As(err, &refusal) {
			return nil, refused(refusal.Reason)
		}
		return nil, unknown()
	}
	if err != nil {
		c.scratch = "" // What an unknown start did stays to be looked at.
	}
	c.own(running, lifetime, now, request)
	if err != nil {
		// The command may run. Its owner is retained and stops it; it never
		// becomes a successful start.
		go c.stop(false)
		return nil, unknown()
	}
	return c, nil
}

func startFence(ctx context.Context, launch fence.Launch) (fencedProcess, error) {
	running, err := fence.Start(ctx, launch)
	if running == nil {
		return nil, err
	}
	return running, err
}

// refused is a start that ran nothing, with its closed reason.
func refused(reason string) error {
	return &domain.NativeFailure{Reason: domain.ParseNativeRefusalReason(reason)}
}

func unknown() error {
	return &domain.NativeFailure{Unknown: true}
}
