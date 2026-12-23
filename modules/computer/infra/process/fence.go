package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/modules/computer/domain/process"
	"github.com/legrch/farol/modules/computer/infra/fence"
)

// errFenceUnknown is no native refusal, so the start that returns it is unknown.
var errFenceUnknown = errors.New("process: fenced outcome unknown")

// Fence is trusted composition input of the Linux route: the measured host and
// the lifetime that owns the commands.
type Fence struct {
	RuntimeID string
	System    fence.System
	Lifetime  context.Context
	Clock     port.Clock
}

// NewFenced prepares one command behind the Linux fence. It starts nothing. The
// same approval, scopes and exclusions decide as in the Seatbelt compiler; what
// Landlock cannot express is refused instead of being left out.
func NewFenced(ctx context.Context, config Fence, command Command, selection SeatbeltSelection, invocation processdomain.Invocation) (client.Selected, error) {
	return newFenced(ctx, config, command, selection, invocation, LiveRootIdentity)
}

func newFenced(ctx context.Context, config Fence, command Command, selection SeatbeltSelection, invocation processdomain.Invocation, identity func(string) (authority.RootIdentity, error)) (client.Selected, error) {
	if ctx == nil || ctx.Err() != nil || config.Lifetime == nil || config.Lifetime.Err() != nil || config.Clock == nil ||
		!bindingID(config.RuntimeID) || invocation.RuntimeID != config.RuntimeID || selection.RuntimeID != config.RuntimeID || command.Environment != nil {
		return nil, refusalAt(nil, fence.Admission)
	}
	invocation = invocation.Clone()
	command = copyCommand(command)
	command.Args, command.Input = invocation.Arguments, invocation.Input
	command.Binding = &InvocationBinding{RuntimeID: invocation.RuntimeID, SessionID: invocation.SessionID, ModelID: invocation.ModelID, AdmissionID: invocation.AdmissionID}
	policy := &fencePolicy{config: config, selection: selection, identities: map[string]authority.RootIdentity{}}
	command.Environment = policy.environment(command.Write)
	// Each directory is measured once, here. The plan and every later
	// comparison carry that object, so another one at its path is refused.
	scopes, err := rootScopedScopes(selection, command)
	if err != nil {
		return nil, refusalAt(err, fence.Confined)
	}
	for _, scope := range scopes {
		measured, err := identity(scope.ScopeRoot)
		if err != nil {
			return nil, refusalAt(err, fence.Workspace)
		}
		if scope.ScopeRoot == command.Root && measured != command.RootIdentity {
			return nil, refusalAt(nil, fence.Workspace)
		}
		policy.identities[scope.ScopeRoot] = measured
	}
	_, digest, err := policy.compile(selection.Snapshot, command)
	if err != nil {
		return nil, err
	}
	command.Confinement = &ConfinementBinding{ProfileSHA256: digest, MechanismSHA256: config.System.Engine.SHA256}
	prepared, err := newPrepared(command, &fenceBoundary{policy: policy}, config.Clock, func(d time.Duration, f func()) timer { return time.AfterFunc(d, f) })
	if err != nil {
		return nil, err
	}
	prepared.execution = config.Lifetime
	return &fencedSelected{Prepared: prepared, policy: policy}, nil
}

type fencedSelected struct {
	*Prepared
	policy *fencePolicy
}

// MatchesPolicy recompiles the plan from the current snapshot without IO.
func (s *fencedSelected) MatchesPolicy(snapshot port.AccessSnapshot) bool {
	return s.policy.matches(s.command, snapshot)
}

var _ client.Selected = (*fencedSelected)(nil)
var _ client.PolicyBound = (*fencedSelected)(nil)

type fencePolicy struct {
	config     Fence
	selection  SeatbeltSelection
	identities map[string]authority.RootIdentity
}

// environment is the root-scoped environment of the Seatbelt route with the
// host's fixed PATH. Git's system files stay unread, as with an installed host
// runtime there.
func (p *fencePolicy) environment(write bool) []string {
	out := seatbeltEnvironment(p.selection, write)
	for index, entry := range out {
		if strings.HasPrefix(entry, "PATH=") {
			out[index] = "PATH=" + strings.Join(p.config.System.Path, ":")
		}
	}
	return append(out, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "PYTHONDONTWRITEBYTECODE=1", "PYTHONNOUSERSITE=1")
}

// compile turns the approval into the plan the kernel enforces, and its digest.
func (p *fencePolicy) compile(snapshot port.AccessSnapshot, command Command) (fence.Plan, string, error) {
	refuse := func() (fence.Plan, string, error) { return fence.Plan{}, "", refusalAt(nil, fence.Confined) }
	s := p.selection
	s.Snapshot = snapshot
	participant, approval := snapshot.Participant, snapshot.Approval
	system := p.config.System
	if participant == nil || approval == nil || !validCommand(command) || command.Binding == nil ||
		command.Binding.RuntimeID != s.RuntimeID || command.Binding.AdmissionID != participant.Grant.AuthorityID || command.WorkspaceID != s.WorkspaceID ||
		!absolutePolicyPath(s.Home) || !absolutePolicyPath(s.Scratch) || !strings.HasPrefix(filepath.Base(s.Scratch), "farol-") ||
		s.FilePolicy != authority.RootScopedFiles || participant.Grant.FilePolicy != s.FilePolicy || approval.FilePolicy != s.FilePolicy ||
		// The filter has no form with a network, so an approved one is not
		// silently narrowed either.
		s.Network != authority.NoNetwork || s.Git != RootScopedGit || s.GitRead != nil || s.GitRuntimeResources != nil || s.HostRuntime != nil ||
		s.ProtectedBundle != nil || s.ProtectedState == nil || !validProtectedBundle(s.ProtectedState) ||
		!digestValue(system.Engine.SHA256) || s.MechanismSHA256 != system.Engine.SHA256 {
		return refuse()
	}
	workspace, found := authority.FindApproved(*approval, s.WorkspaceID)
	scope, scoped := authority.FindScope(participant.Grant, s.WorkspaceID)
	if !found || !scoped || workspace.Root != command.Root || !insidePolicy(scope.Root, command.Cwd) || (s.UserGitSettings && !workspace.GitHistoryApproved) ||
		participant.Grant.ComputerID != approval.ComputerID || participant.Grant.ComputerGeneration != approval.Generation || participant.Grant.OwnerID != approval.OwnerID ||
		participant.Grant.Commands != authority.WorkspaceCommands || approval.Commands != authority.WorkspaceCommands ||
		!slices.Contains(participant.Grant.Capabilities, authority.Shell) || !slices.Contains(approval.Capabilities, authority.Shell) ||
		(command.Write && (scope.Access != authority.WriteAccess || workspace.Access != authority.WriteAccess || participant.MutationOwnership != authority.TaskOwnership)) {
		return refuse()
	}
	if !slices.Contains(system.Tools, fence.Pin{Path: command.Executable, SHA256: command.ExecutableSHA256}) || !slices.Equal(command.Environment, p.environment(command.Write)) {
		return refuse()
	}
	// This refuses every exclusion of a selected workspace and every one that
	// overlaps a selected root. Landlock cannot take a path back from an
	// approved directory, so nothing else may decide about them here.
	scopes, err := rootScopedScopes(s, command)
	if err != nil {
		return fence.Plan{}, "", refusalAt(err, fence.Confined)
	}
	plan := fence.Plan{Executable: fence.Pin{Path: command.Executable, SHA256: command.ExecutableSHA256}, Arguments: slices.Clone(command.Args),
		Environment: slices.Clone(command.Environment), Cwd: command.Cwd, System: slices.Clone(system.Trees), Files: slices.Clone(system.Files),
		Shields: []fence.Shield{{Path: s.ProtectedState.Path}, {Path: system.Engine.Path, WriteOnly: true}}, Budget: authority.ProcessExecutionLifetime}
	for _, exclusion := range slices.Concat(approval.ExcludedPaths, participant.Grant.ExcludedPaths) {
		plan.Shields = append(plan.Shields, fence.Shield{Path: exclusion.Path})
	}
	var ok bool
	if plan.Scratch, ok = fenceTree(s.Scratch, s.ScratchIdentity, fence.Private); !ok {
		return refuse()
	}
	for _, scope := range scopes {
		access := fence.Read
		if scope.Access == authority.WriteAccess {
			access = fence.Write
		}
		// A root that was not measured has no object to hold it to. Names are
		// compared without case, as everywhere in the policy.
		tree, ok := fenceTree(scope.ScopeRoot, p.identities[scope.ScopeRoot], access)
		if !ok || comparableOverlap(scope.ScopeRoot, s.ProtectedState.Path) {
			return refuse()
		}
		plan.Roots = append(plan.Roots, tree)
	}
	if s.UserGitSettings {
		for _, name := range []string{".gitconfig", ".config/git/config", ".config/git/ignore", ".config/git/attributes"} {
			plan.Files = append(plan.Files, fence.File{Path: filepath.Join(s.Home, name)})
		}
	}
	encoded, err := json.Marshal(struct {
		Plan  fence.Plan
		Tools []fence.Pin
	}{plan, system.Tools})
	if err != nil {
		return refuse()
	}
	digest := sha256.Sum256(encoded)
	return plan, hex.EncodeToString(digest[:]), nil
}

func fenceTree(path string, identity authority.RootIdentity, access fence.Access) (fence.Tree, bool) {
	device, deviceErr := strconv.ParseUint(identity.Device, 10, 64)
	inode, inodeErr := strconv.ParseUint(identity.Inode, 10, 64)
	return fence.Tree{Path: path, Device: device, Inode: inode, Access: access}, deviceErr == nil && inodeErr == nil && inode != 0
}

// matches is the comparison of Seatbelt.matchesPolicy for this route.
func (p *fencePolicy) matches(command Command, snapshot port.AccessSnapshot) bool {
	if snapshot.Participant == nil || snapshot.Approval == nil || command.Confinement == nil {
		return false
	}
	original, current := p.selection.Snapshot, snapshot
	if current.Participant.ParticipantID != original.Participant.ParticipantID || current.Participant.Grant.Identity != original.Participant.Grant.Identity ||
		current.Participant.Grant.AuthorityID != original.Participant.Grant.AuthorityID || current.Participant.Grant.ComputerID != original.Participant.Grant.ComputerID ||
		current.Participant.Grant.ComputerGeneration != original.Participant.Grant.ComputerGeneration ||
		current.Approval.Generation != original.Approval.Generation || current.Approval.ComputerID != original.Approval.ComputerID {
		return false
	}
	_, digest, err := p.compile(snapshot, command)
	return err == nil && digest == command.Confinement.ProfileSHA256
}

type fenceBoundary struct {
	policy *fencePolicy
	// start and tools are the fence's own, except in portable tests.
	start func(context.Context, fence.Launch) (fencedProcess, error)
	tools func(context.Context) ([]fence.Pin, error)
}

type fencedProcess interface {
	Wait() (fence.Result, error)
	Kill() error
}

var _ leaseBoundary = (*fenceBoundary)(nil)

// Start has no lease and so no deadline.
func (*fenceBoundary) Start(context.Context, Command, func(context.Context) error, io.Writer, io.Writer) (owned, error) {
	return nil, refusalAt(nil, fence.Admission)
}

func (b *fenceBoundary) StartLease(ctx context.Context, command Command, request client.Spawn, stdout, stderr io.Writer) (owned, error) {
	clock, lifetime := b.policy.config.Clock, b.policy.config.Lifetime
	left := request.Deadline.Sub(clock.Now())
	if ctx == nil || ctx.Err() != nil || lifetime.Err() != nil || request.Check == nil || left <= 0 || left > authority.ProcessExecutionLifetime {
		return nil, refusalAt(nil, fence.Admission)
	}
	for _, value := range slices.Concat(command.Args, command.Environment) {
		if !utf8.ValidString(value) {
			return nil, refusalAt(nil, fence.Admission)
		}
	}
	plan, digest, err := b.policy.compile(b.policy.selection.Snapshot, command)
	if err != nil {
		return nil, err
	}
	if command.Confinement == nil || digest != command.Confinement.ProfileSHA256 {
		return nil, refusalAt(nil, fence.Confined)
	}
	start, tools := b.start, b.tools
	if start == nil {
		start, tools = startFence, fence.Tools
	}
	// Both the caller and the lifetime end the start; only the lifetime and
	// the deadline end the command.
	bounded, cancel := context.WithTimeout(ctx, left)
	defer cancel()
	defer context.AfterFunc(lifetime, cancel)()
	if measured, err := tools(bounded); err != nil || !slices.Equal(measured, b.policy.config.System.Tools) {
		return nil, refusalAt(nil, fence.Executable)
	}
	// The engine's own timer is the deadline. This one ends the command when
	// the engine is stuck.
	plan.Budget = left + 2*time.Second
	running, err := start(bounded, fence.Launch{Plan: plan, Input: command.Input, Stdout: stdout, Stderr: stderr, Check: func() error {
		if !clock.Now().Before(request.Deadline) {
			return context.DeadlineExceeded
		}
		return request.Check(bounded)
	}})
	if running == nil {
		var refused *fence.Refusal
		if errors.As(err, &refused) {
			return nil, fenceRefusal(refused.Reason)
		}
		return nil, errFenceUnknown
	}
	if writer, ok := stdout.(output); ok {
		writer.child.mutex.Lock()
		writer.child.supervisor = processdomain.SupervisorRunning
		writer.child.mutex.Unlock()
	}
	child := &fencedChild{process: running, scratch: plan.Scratch.Path}
	if err != nil {
		return child, errFenceUnknown
	}
	return child, nil
}

func startFence(ctx context.Context, launch fence.Launch) (fencedProcess, error) {
	process, err := fence.Start(ctx, launch)
	if process == nil {
		return nil, err
	}
	return process, err
}

// fenceRefusal keeps the closed reason of a stage that refused.
func fenceRefusal(reason string) error {
	switch reason {
	case fence.Admission:
		return refusalAt(nil, fence.Admission)
	case fence.Executable:
		return refusalAt(nil, fence.Executable)
	case fence.Workspace:
		return refusalAt(nil, fence.Workspace)
	case fence.Cwd:
		return refusalAt(nil, fence.Cwd)
	case fence.Directory:
		return refusalAt(nil, fence.Directory)
	case fence.Filesystem:
		return refusalAt(nil, fence.Filesystem)
	case fence.Helper:
		return refusalAt(nil, fence.Helper)
	}
	return refusalAt(nil, fence.Confined)
}

type fencedChild struct {
	process fencedProcess
	scratch string
}

func (c *fencedChild) Kill() error { return c.process.Kill() }

func (c *fencedChild) Wait() (exit, error) {
	result, err := c.process.Wait()
	if err != nil {
		return exit{}, err
	}
	if result.Clean {
		// No process is left that could use it, so unlike on macOS the private
		// directory does not outlive its command.
		_ = os.RemoveAll(c.scratch)
	}
	return exit{Code: result.Code, Signal: result.Signal, Waited: result.Exited, Drained: result.Drained,
		supervisorExited: result.Supervised, groupGone: result.Clean}, nil
}
