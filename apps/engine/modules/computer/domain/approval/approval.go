// Package approval projects the owner's saved Computer settings into the
// approval they publish and into the identity of the consent they gave.
package approval

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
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

// Publishable reports whether the approval may be published. An explicit empty
// selection may. An unbound one may not, nor one with more folders or excluded
// paths than an approval holds.
func (d Derived) Publishable() bool {
	return !d.Unbound && len(d.Approval.Workspaces) <= authority.ApprovedWorkspaces &&
		len(d.Approval.ExcludedPaths) <= authority.ApprovedExclusions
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
			ShellVerified:      RestrictedShell(computer.Commands, computer.FilePolicy) && FolderProven(computer, readiness, saved),
		}
		if saved.GitMetadata != nil {
			metadata := *saved.GitMetadata
			workspace.GitMetadata = &metadata
		}
		approval.Workspaces = append(approval.Workspaces, workspace)
		for _, path := range saved.ExcludedPaths {
			approval.ExcludedPaths = append(approval.ExcludedPaths, authority.Exclusion{
				WorkspaceID:       saved.WorkspaceID,
				Path:              path,
				RestrictionSource: authority.ComputerApprovalSource,
			})
		}
		write = write || saved.Access == authority.WriteAccess
		shell = shell || workspace.ShellVerified
	}
	hasFolders := len(approval.Workspaces) != 0
	if !hasFolders && approval.Commands != authority.FullCommands {
		approval.Commands = authority.NoCommands
	} else if approval.Commands == authority.WorkspaceCommands && !shell {
		approval.Commands = authority.VerificationCommands
	}
	approval.Capabilities = capabilities(approval.Commands, hasFolders, write, shell)
	return Derived{
		Approval: approval,
		Unbound:  !hasFolders && len(computer.Workspaces) > 0 && approval.Commands != authority.FullCommands,
	}
}

// capabilities orders both the consent limits and the published grant. Only
// publication requires evidence for a restricted shell.
func capabilities(commands authority.Commands, folders, write, restricted bool) []authority.Capability {
	var out []authority.Capability
	if folders {
		out = append(out, authority.List, authority.Read, authority.Search)
		if commands != authority.NoCommands {
			out = append(out, authority.Verify)
		}
	}
	if commands == authority.FullCommands || folders && restricted {
		out = append(out, authority.Shell)
	}
	if write {
		out = append(out, authority.Write)
	}
	return out
}

// RestrictedShell is the owner's choice, before any folder evidence is applied.
func RestrictedShell(commands authority.Commands, policy authority.FilePolicy) bool {
	return commands == authority.WorkspaceCommands && policy == authority.RootScopedFiles
}

// FolderProven reports whether the current build checked this folder identity
// in the current generation, independently of the owner's command choice.
func FolderProven(computer snapshot.Computer, readiness snapshot.Readiness, workspace snapshot.Workspace) bool {
	verified := readiness.Verified
	return readiness.Reachable == snapshot.Reachable && !readiness.OutcomeUnknown &&
		verified != nil && verified.ConfigRevision == computer.Generation &&
		folder.Checked(workspace, computer.Generation, verified.BuildID)
}

func stated(value *bool) bool {
	return value != nil && *value
}
