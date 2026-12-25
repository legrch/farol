// Package shell is the qualified connector shell producer: it selects one
// root-scoped supervised bash launch over the native process package and
// allocates its private scratch directory. It never reserves, spawns or
// signals; the connector process service does both. Its errors are the
// facts of a refused preparation; the process service classifies them.
package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/fence"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	"github.com/legrch/farol/pkg/profile"
)

// ErrUnavailable is a preparation that cannot proceed; it discloses no cause.
var ErrUnavailable = errors.New("shell: preparation unavailable")

// Config is trusted boot input only. The release loader must authenticate
// support and attest the complete protected bundle before constructing a
// Factory. Hash equality and native measurement cannot issue that release
// acceptance. NativeRuntime supplies it only from the builder-selected
// private launch pipe.
type Config struct {
	RuntimeID, Home string
	Support         nativeprocess.RootScopedPlatformSupport
	Watchdog        nativeprocess.WatchdogSelection
	// fenced selects the platform's own kernel fence, which Host sets.
	fenced bool
}

// Scratch is one allocated private scratch directory and its identity.
type Scratch struct {
	Path     string
	Identity authority.RootIdentity
}

// Factory selects one qualified shell launch per admitted execution lease.
type Factory struct {
	config         Config
	lifetime       context.Context
	clock          port.Clock
	valid          func(string) bool
	protectedState *nativeprocess.ProtectedBundle
	scratch        func(context.Context) (Scratch, error)
	rootIdentity   func(string) (authority.RootIdentity, error)
	prepare        func(context.Context, nativeprocess.Command, nativeprocess.SeatbeltSelection, process.Invocation) (client.Selected, error)
}

func validProtectedState(state port.Root) bool {
	if !profile.ValidPath(state.Path) {
		return false
	}
	for _, value := range []string{state.Device, state.Inode} {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || strconv.FormatUint(n, 10) != value {
			return false
		}
	}
	return state.Inode != "0"
}

// New checks the trusted support and returns its Factory. valid accepts an
// operation-style identifier, as the desktop wire does.
func New(ctx context.Context, config Config, clock port.Clock, state port.Root, valid func(string) bool) (*Factory, error) {
	if ctx == nil || ctx.Err() != nil || clock == nil || valid == nil || !valid(config.RuntimeID) || strings.Contains(config.RuntimeID, "/") ||
		!profile.ValidPath(config.Home) || !validProtectedState(state) || config.Support.ProtectedBundle == nil || config.Support.Architecture != "arm64" ||
		config.Watchdog.Executable != config.Support.Watchdog || config.Watchdog.SourceSHA256 != config.Support.WatchdogSourceSHA256 ||
		len(config.Watchdog.Source) == 0 || len(config.Watchdog.Source) > 64*1024 || !utf8.Valid(config.Watchdog.Source) {
		return nil, ErrUnavailable
	}
	sourceHash := sha256.Sum256(config.Watchdog.Source)
	if hex.EncodeToString(sourceHash[:]) != config.Watchdog.SourceSHA256 {
		return nil, ErrUnavailable
	}
	config.Support.Imports = slices.Clone(config.Support.Imports)
	config.Support.Executables = slices.Clone(config.Support.Executables)
	bundle := *config.Support.ProtectedBundle
	config.Support.ProtectedBundle = &bundle
	config.Watchdog.Source = slices.Clone(config.Watchdog.Source)
	if _, ok := bash(config.Support); !ok {
		return nil, ErrUnavailable
	}
	strategy, err := nativeprocess.NewRootScopedPlatformStrategy(ctx, config.Support, clock)
	if err != nil {
		return nil, ErrUnavailable
	}
	f := &Factory{config: config, lifetime: ctx, clock: clock, valid: valid, protectedState: &nativeprocess.ProtectedBundle{Path: state.Path, Identity: authority.RootIdentity{Device: state.Device, Inode: state.Inode}}, scratch: newScratch, rootIdentity: nativeprocess.LiveRootIdentity}
	f.prepare = func(ctx context.Context, command nativeprocess.Command, policy nativeprocess.SeatbeltSelection, invocation process.Invocation) (client.Selected, error) {
		preparer, err := nativeprocess.NewRootScopedSupervisedPreparer(config.RuntimeID, command, policy, strategy, config.Watchdog, f.lifetime, clock)
		if err != nil {
			return nil, err
		}
		return preparer.Prepare(ctx, invocation)
	}
	return f, nil
}

// Selection is the shell selection of one launch, nil for none. A launch without
// trusted shell metadata, and unsupported or changed native support, withhold
// only the shell: the file Computer keeps its own independently valid route.
func Selection(ctx context.Context, config *Config, clock port.Clock, state port.Root, valid func(string) bool) capability.ShellSelection {
	if config == nil {
		return nil
	}
	create := New
	if config.fenced {
		create = newFenced
	}
	factory, err := create(ctx, *config, clock, state, valid)
	if err != nil {
		return nil
	}
	return factory.Select
}

func bash(support nativeprocess.RootScopedPlatformSupport) (nativeprocess.ExecutablePin, bool) {
	for _, pin := range support.Executables {
		if pin.Path == "/bin/bash" || pin.Path == fence.Shell {
			return pin, true
		}
	}
	return nativeprocess.ExecutablePin{}, false
}

// Select consumes the SAME admitted lease. Native preparation happens outside
// snapshot callbacks and within its original deadline. It neither reserves
// nor dispatches; the connector process owner does both. Select is a
// capability.ShellSelection.
func (f *Factory) Select(ctx context.Context, lease capability.Execution, request client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
	refuse := func(err error) (client.Prepared, client.ObservationWorkspace, error) {
		if err == nil {
			err = ErrUnavailable
		}
		return nil, nil, err
	}
	if f == nil || f.clock == nil || f.lifetime == nil || f.valid == nil || f.scratch == nil || f.rootIdentity == nil || f.prepare == nil || f.protectedState == nil || ctx == nil || lease == nil {
		return refuse(nil)
	}
	// These are pre-dispatch facts, not guesses about an attempted child effect.
	timingFailure := func(current context.Context) error {
		if !f.clock.Now().Before(lease.Deadline()) || current.Err() == context.DeadlineExceeded {
			return authority.Fail("PROCESS_PREPARATION_DEADLINE", "computer-policy")
		}
		if current.Err() != nil || f.lifetime.Err() != nil {
			return authority.Fail("PROCESS_CANCELLED", "computer-policy")
		}
		return nil
	}
	if err := timingFailure(ctx); err != nil {
		return refuse(err)
	}
	if !f.valid(request.WorkspaceID) || !authority.RelativeCwd(request.RelativeCwd) || len(request.RelativeCwd) > 4096 ||
		len(request.Command) == 0 || len(request.Command) > 65536 || strings.ContainsRune(request.Command, 0) || !utf8.ValidString(request.Command) ||
		len(request.Stdin) > 262144 || !utf8.ValidString(request.Stdin) {
		return refuse(authority.Fail("PROCESS_PREPARATION_SCOPE_REFUSED", "computer-policy"))
	}
	preparation, cancel := context.WithDeadline(ctx, lease.Deadline())
	defer cancel()
	stopLifetime := context.AfterFunc(f.lifetime, cancel)
	defer stopLifetime()
	var snapshot port.AccessSnapshot
	var workspace authority.ApprovedWorkspace
	var cwd string
	err := lease.WithSnapshot(preparation, lease.Binding().ParticipantID, func(current port.AccessSnapshot) error {
		if current.Participant == nil || current.Approval == nil {
			return authority.Fail("PROCESS_PREPARATION_AUTHORIZATION_CHANGED", "computer-policy")
		}
		if current.Approval.FilePolicy != authority.RootScopedFiles || current.Participant.Grant.FilePolicy != authority.RootScopedFiles {
			return authority.Fail("PROCESS_PREPARATION_POLICY_MISMATCH", "computer-policy")
		}
		approved, ok := authority.FindApproved(*current.Approval, request.WorkspaceID)
		if !ok {
			return authority.Fail("PROCESS_PREPARATION_SCOPE_REFUSED", "computer-policy")
		}
		if !approved.ShellVerified || !profile.ValidPath(approved.Root) {
			return authority.Fail("PROCESS_PREPARATION_WORKSPACE_STALE", "computer-policy")
		}
		cwd = filepath.Join(approved.Root, request.RelativeCwd)
		action := authority.Action{Identity: lease.Binding().Identity, Operation: authority.Operation{
			Kind: authority.Shell, WorkspaceID: request.WorkspaceID, Path: cwd, Write: request.Write}}
		if err := authority.AuthorizeComputer(*current.Participant, *current.Approval, action, f.clock.Now()); err != nil {
			return err
		}
		participant, approval := *current.Participant, current.Approval.Clone()
		participant.Grant = participant.Grant.Clone()
		snapshot = port.AccessSnapshot{Participant: &participant, Approval: &approval}
		workspace = approved
		return nil
	})
	if err != nil {
		return refuse(err)
	}
	if err := timingFailure(preparation); err != nil {
		return refuse(err)
	}
	if snapshot.Participant == nil {
		return refuse(nil)
	}
	scratch, err := f.scratch(preparation)
	if err != nil {
		return refuse(err)
	}
	if f.config.fenced {
		// Nothing has run, so on this route a refusal keeps no empty directory.
		keep := refuse
		refuse = func(err error) (client.Prepared, client.ObservationWorkspace, error) {
			_ = os.Remove(scratch.Path)
			return keep(err)
		}
	}
	if err := timingFailure(preparation); err != nil {
		return refuse(err)
	}
	pin, ok := bash(f.config.Support)
	if !ok {
		return refuse(nil)
	}
	// Path-bound approval: the saved pair is diagnostic; the command carries
	// the live witness measured now, which every later native check binds to.
	rootIdentity, err := f.rootIdentity(workspace.Root)
	if err != nil {
		return refuse(err)
	}
	command := nativeprocess.Command{WorkspaceID: workspace.WorkspaceID, Root: workspace.Root, Cwd: cwd,
		RootIdentity: rootIdentity, Executable: pin.Path, ExecutableSHA256: pin.SHA256, Write: request.Write}
	var hostRuntime *nativeprocess.HostRuntimePlan
	if f.config.Support.HostRuntimePolicy == nativeprocess.InstalledHostRuntimeAssurance {
		hostRuntime, err = nativeprocess.DiscoverInstalledHostRuntime(preparation)
		if err != nil {
			return refuse(err)
		}
	}
	policy := nativeprocess.SeatbeltSelection{FilePolicy: authority.RootScopedFiles, Snapshot: snapshot, RuntimeID: f.config.RuntimeID,
		WorkspaceID: workspace.WorkspaceID, Home: f.config.Home, Scratch: scratch.Path, ScratchIdentity: scratch.Identity,
		MechanismSHA256: f.config.Support.Mechanism.SHA256, Executables: slices.Clone(f.config.Support.Executables),
		ProtectedImages:     []nativeprocess.ExecutablePin{f.config.Support.Backend, f.config.Support.Watchdog},
		GitRuntimeResources: f.config.Support.GitRuntimeResources, ProtectedBundle: f.config.Support.ProtectedBundle, Network: authority.NoNetwork, Git: nativeprocess.RootScopedGit,
		UserGitSettings: workspace.GitHistoryApproved, HostRuntime: hostRuntime, ProtectedState: f.protectedState}
	invocation := process.Invocation{RuntimeID: f.config.RuntimeID, SessionID: lease.Binding().SessionID, ModelID: "chatgpt",
		AdmissionID: snapshot.Participant.Grant.AuthorityID, Arguments: []string{"--noprofile", "--norc", "-c", request.Command}, Input: []byte(request.Stdin)}
	selected, err := f.prepare(preparation, command, policy, invocation)
	if err != nil {
		return refuse(err)
	}
	if err := timingFailure(preparation); err != nil {
		return refuse(err)
	}
	if selected == nil {
		return refuse(nil)
	}
	bound, ok := selected.(client.PolicyBound)
	if !ok {
		return refuse(nil)
	}
	// Revalidate the original lease after all native yields. Start performs its
	// own later check and owns the only reservation and child lifetime.
	if err := lease.WithSnapshot(preparation, lease.Binding().ParticipantID, func(current port.AccessSnapshot) error {
		if err := timingFailure(preparation); err != nil {
			return err
		}
		if !bound.MatchesPolicy(current) {
			return authority.Fail("PROCESS_PREPARATION_AUTHORIZATION_CHANGED", "computer-policy")
		}
		return nil
	}); err != nil {
		return refuse(err)
	}
	seal := selected.Seal()
	if seal.WorkspaceID != command.WorkspaceID || seal.Root != command.Root || seal.Cwd != command.Cwd || seal.RootIdentity != command.RootIdentity || seal.Write != command.Write {
		return refuse(authority.Fail("PROCESS_PREPARATION_SCOPE_REFUSED", "computer-policy"))
	}
	observer, err := nativeprocess.NewObservationWorkspace(client.ObservedWorkspace{
		WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	if err != nil {
		return refuse(err)
	}
	return selected, observer, nil
}
