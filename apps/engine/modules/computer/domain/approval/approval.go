// Package approval projects the owner's saved Computer settings into the
// approval they publish and into the identity of the consent they gave.
package approval

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

const owner = "owner-desktop"

// Derived is what one saved settings snapshot approves at one moment.
type Derived struct {
	Approval authority.Approval
	// Unbound says folders are saved and none has a verified identity. That is
	// not an explicit empty selection, so the approval must not be published.
	Unbound bool
}

// Derive grants only what the saved choices and their own evidence support. A
// folder without a verified identity is left out, and restricted Shell needs a folder
// check of exactly this generation, build and folder object.
func Derive(computer snapshot.Computer, readiness snapshot.Readiness, now time.Time) Derived {
	approval := authority.Approval{
		OwnerID:    owner,
		ComputerID: computer.ComputerID,
		Generation: computer.Generation,
		Network:    computer.Commands.Network(),
		Commands:   computer.Commands,
		// The wire carries whole milliseconds.
		ExpiresAt: time.UnixMilli(now.UnixMilli()).Add(authority.TaskGrantLifetime).UTC(),
	}
	if computer.FilePolicy == authority.RootScopedFiles {
		approval.FilePolicy = computer.FilePolicy
	}
	write, shell := false, false
	for _, saved := range computer.Workspaces {
		if saved.RootIdentity == nil {
			continue
		}
		workspace := authority.ApprovedWorkspace{
			WorkspaceID:        saved.WorkspaceID,
			Root:               saved.Root,
			Access:             saved.Access,
			RootIdentity:       *saved.RootIdentity,
			GitHistoryApproved: stated(saved.GitHistoryApproved),
			ShellVerified:      shellVerified(computer, readiness, saved),
		}
		if saved.GitMetadata != nil {
			metadata := *saved.GitMetadata
			workspace.GitMetadata = &metadata
		}
		approval.Workspaces = append(approval.Workspaces, workspace)
		for _, path := range saved.ExcludedPaths {
			approval.ExcludedPaths = append(approval.ExcludedPaths, authority.Exclusion{WorkspaceID: saved.WorkspaceID, Path: path, RestrictionSource: authority.ComputerApprovalSource})
		}
		write = write || saved.Access == authority.WriteAccess
		shell = shell || workspace.ShellVerified
	}
	unbound := len(computer.Workspaces) > 0 && len(approval.Workspaces) == 0
	if len(approval.Workspaces) == 0 {
		if approval.Commands == authority.FullCommands {
			approval.Capabilities = []authority.Capability{authority.Shell}
			return Derived{Approval: approval}
		}
		approval.Commands = authority.NoCommands
		return Derived{Approval: approval, Unbound: unbound}
	}
	if approval.Commands == authority.WorkspaceCommands && !shell {
		approval.Commands = authority.VerificationCommands
	}
	approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Search}
	if approval.Commands != authority.NoCommands {
		approval.Capabilities = append(approval.Capabilities, authority.Verify)
	}
	if shell || approval.Commands == authority.FullCommands {
		approval.Capabilities = append(approval.Capabilities, authority.Shell)
	}
	if write {
		approval.Capabilities = append(approval.Capabilities, authority.Write)
	}
	return Derived{Approval: approval}
}

// shellVerified treats every missing or unknown piece of evidence as absent: an
// unknown Computer state never verifies a restricted shell.
func shellVerified(computer snapshot.Computer, readiness snapshot.Readiness, workspace snapshot.Workspace) bool {
	verified, check := readiness.Verified, workspace.AccessCheck
	return computer.FilePolicy == authority.RootScopedFiles &&
		computer.Commands == authority.WorkspaceCommands &&
		readiness.Reachable == snapshot.Reachable &&
		!readiness.OutcomeUnknown &&
		verified != nil && check != nil && workspace.RootIdentity != nil &&
		verified.ConfigRevision == computer.Generation &&
		check.ComputerGeneration == computer.Generation &&
		check.BuildID == verified.BuildID &&
		check.RootIdentity == *workspace.RootIdentity
}

func stated(value *bool) bool { return value != nil && *value }
