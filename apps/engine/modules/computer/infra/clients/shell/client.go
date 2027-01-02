// Package shell is the qualified connector shell producer: it selects one
// root-scoped supervised bash launch over the native process package and
// allocates its private scratch directory. It never reserves, spawns or
// signals; the connector process service does both. Its errors are the
// facts of a refused preparation; the process service classifies them.
package shell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/pkg/fence"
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
	RuntimeID string
	Home      string
	Support   processclient.RootScopedPlatformSupport
	// fenced selects the platform's own kernel fence, which Host sets.
	fenced bool
}

// Scratch is one allocated private scratch directory and its identity.
type Scratch struct {
	Path     string
	Identity authority.RootIdentity
}

// Client selects one qualified shell launch per admitted execution lease.
type Client struct {
	config         Config
	lifetime       context.Context
	clock          clock.Clock
	valid          func(string) bool
	protectedState *processclient.ProtectedBundle
	scratch        func(context.Context) (Scratch, error)
	rootIdentity   func(string) (authority.RootIdentity, error)
	prepare        func(context.Context, processclient.Command, processclient.SeatbeltSelection, process.Invocation) (clientport.Prepared, error)
}

func validProtectedState(state workspace.Root) bool {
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
func New(ctx context.Context, config Config, now clock.Clock, state workspace.Root, valid func(string) bool) (*Client, error) {
	if ctx == nil || ctx.Err() != nil || now == nil || valid == nil || !valid(config.RuntimeID) || strings.Contains(config.RuntimeID, "/") ||
		!profile.ValidPath(config.Home) || !validProtectedState(state) || config.Support.ProtectedBundle == nil || config.Support.Architecture != "arm64" {
		return nil, ErrUnavailable
	}
	config.Support.Imports = slices.Clone(config.Support.Imports)
	config.Support.Executables = slices.Clone(config.Support.Executables)
	bundle := *config.Support.ProtectedBundle
	config.Support.ProtectedBundle = &bundle
	if _, ok := bash(config.Support); !ok {
		return nil, ErrUnavailable
	}
	strategy, err := processclient.NewRootScopedPlatformStrategy(ctx, config.Support, now)
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	f := &Client{
		config:   config,
		lifetime: ctx,
		clock:    now,
		valid:    valid,
		protectedState: &processclient.ProtectedBundle{
			Path: state.Path,
			Identity: authority.RootIdentity{
				Device: state.Device,
				Inode:  state.Inode,
			},
		},
		scratch:      newScratch,
		rootIdentity: processclient.LiveRootIdentity,
	}
	f.prepare = func(ctx context.Context, command processclient.Command, policy processclient.SeatbeltSelection, invocation process.Invocation) (clientport.Prepared, error) {
		scratch := Scratch{
			Path:     policy.Scratch,
			Identity: policy.ScratchIdentity,
		}
		preparer, err := processclient.NewRootScopedSupervisedPreparer(config.RuntimeID, command, policy, strategy, f.lifetime, now, scratch.releaseCaches)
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
func Selection(ctx context.Context, config *Config, now clock.Clock, state workspace.Root, valid func(string) bool) (capabilityport.ShellSelection, domain.NativeRefusalReason) {
	if config == nil {
		return nil, domain.RefusalConfinementPolicy
	}
	create := New
	if config.fenced {
		create = newFenced
	}
	factory, err := create(ctx, *config, now, state, valid)
	if err != nil {
		var failure *domain.NativeFailure
		if errors.As(err, &failure) {
			return nil, domain.ParseNativeRefusalReason(string(failure.Reason))
		}
		return nil, domain.RefusalConfinementPolicy
	}
	return factory.Select, ""
}

func bash(support processclient.RootScopedPlatformSupport) (processclient.ExecutablePin, bool) {
	for _, pin := range support.Executables {
		if pin.Path == "/bin/bash" || pin.Path == fence.Shell {
			return pin, true
		}
	}
	return processclient.ExecutablePin{}, false
}

// Select consumes the SAME admitted lease. Native preparation happens outside
// snapshot callbacks and within its original deadline. It neither reserves
// nor dispatches; the connector process owner does both. Select is a
// capability.ShellSelection.
func (f *Client) Select(ctx context.Context, lease capabilityport.Execution, request process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
	refuse := func(err error) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		if err == nil {
			err = ErrUnavailable
		}
		return nil, nil, err
	}
	model := audit.SourceOf(request.Client).ModelID()
	if model == "" || f == nil || f.clock == nil || f.lifetime == nil || f.valid == nil || f.scratch == nil || f.rootIdentity == nil || f.prepare == nil || f.protectedState == nil || ctx == nil || lease == nil {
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
	var snapshot authority.Snapshot
	var folder authority.ApprovedWorkspace
	var cwd string
	err := lease.WithSnapshot(preparation, repoport.WithSnapshotParams{
		ParticipantID: lease.Binding().ParticipantID,
		Inspect: func(current authority.Snapshot) error {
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
			action := authority.Action{
				Identity: lease.Binding().Identity,
				Operation: authority.Operation{
					Kind:        authority.Shell,
					WorkspaceID: request.WorkspaceID,
					Path:        cwd,
					Write:       request.Write,
				},
			}
			if err := authority.AuthorizeComputer(*current.Participant, *current.Approval, action, f.clock.Now()); err != nil {
				return err
			}
			participant, approval := *current.Participant, current.Approval.Clone()
			participant.Grant = participant.Grant.Clone()
			snapshot = authority.Snapshot{
				Participant: &participant,
				Approval:    &approval,
			}
			folder = approved
			return nil
		},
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
		refuse = func(err error) (clientport.Prepared, clientport.ObservationWorkspace, error) {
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
	rootIdentity, err := f.rootIdentity(folder.Root)
	if err != nil {
		return refuse(err)
	}
	command := processclient.Command{
		WorkspaceID:      folder.WorkspaceID,
		Root:             folder.Root,
		Cwd:              cwd,
		RootIdentity:     rootIdentity,
		Executable:       pin.Path,
		ExecutableSHA256: pin.SHA256,
		Write:            request.Write,
	}
	var hostRuntime *processclient.HostRuntimePlan
	var login processclient.Login
	if f.config.Support.HostRuntimePolicy == processclient.InstalledHostRuntimeAssurance {
		owner, err := loginAccount(preparation)
		if err != nil {
			return refuse(err)
		}
		hostRuntime, err = processclient.DiscoverInstalledHostRuntime(preparation)
		if err != nil {
			return refuse(err)
		}
		login = owner.workspaceLogin("/", hostRuntime.GitBin())
	}
	policy := processclient.SeatbeltSelection{
		Login:               login,
		FilePolicy:          authority.RootScopedFiles,
		Snapshot:            snapshot,
		RuntimeID:           f.config.RuntimeID,
		WorkspaceID:         folder.WorkspaceID,
		Home:                f.config.Home,
		Scratch:             scratch.Path,
		ScratchIdentity:     scratch.Identity,
		MechanismSHA256:     f.config.Support.Mechanism.SHA256,
		Executables:         slices.Clone(f.config.Support.Executables),
		ProtectedImages:     []processclient.ExecutablePin{f.config.Support.Backend},
		GitRuntimeResources: f.config.Support.GitRuntimeResources,
		ProtectedBundle:     f.config.Support.ProtectedBundle,
		Network:             authority.NoNetwork,
		Git:                 processclient.RootScopedGit,
		UserGitSettings:     folder.GitHistoryApproved,
		HostRuntime:         hostRuntime,
		ProtectedState:      f.protectedState,
	}
	invocation := process.Invocation{
		RuntimeID:   f.config.RuntimeID,
		SessionID:   lease.Binding().SessionID,
		ModelID:     model,
		AdmissionID: snapshot.Participant.Grant.AuthorityID,
		Arguments:   []string{"--noprofile", "--norc", "-c", request.Command},
		Input:       []byte(request.Stdin),
	}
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
	// Revalidate the original lease after all native yields. Start performs its
	// own later check and owns the only reservation and child lifetime.
	if err := lease.WithSnapshot(preparation, repoport.WithSnapshotParams{
		ParticipantID: lease.Binding().ParticipantID,
		Inspect: func(current authority.Snapshot) error {
			if err := timingFailure(preparation); err != nil {
				return err
			}
			if !selected.MatchesPolicy(current) {
				return authority.Fail("PROCESS_PREPARATION_AUTHORIZATION_CHANGED", "computer-policy")
			}
			return nil
		},
	}); err != nil {
		return refuse(err)
	}
	seal := selected.Seal()
	if seal.WorkspaceID != command.WorkspaceID || seal.Root != command.Root || seal.Cwd != command.Cwd || seal.RootIdentity != command.RootIdentity || seal.Write != command.Write {
		return refuse(authority.Fail("PROCESS_PREPARATION_SCOPE_REFUSED", "computer-policy"))
	}
	observer, err := processclient.NewObservationWorkspace(clientport.ObservedWorkspace{
		WorkspaceID:  seal.WorkspaceID,
		Root:         seal.Root,
		RootIdentity: seal.RootIdentity,
	})
	if err != nil {
		return refuse(err)
	}
	return selected, observer, nil
}
