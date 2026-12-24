package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Each change to this Mac as a whole moves the approval generation and
// withdraws the verification made under the old one.

// Rename names this Mac. The caller has trimmed and bounded the name. Renaming
// to the same name is still a change.
func Rename(state State, name string) (Delta, error) {
	next := authorize(state)
	next.Computer.Name = name
	needs := "Add a read-only workspace."
	if len(next.Computer.Workspaces) > 0 {
		needs = "Verify read access after changing This Mac."
	}
	next.Step = withdrawn(next.Step, needs)
	return settle(state, next), nil
}

// SetCommands changes the command authority, which withdraws every folder's Git
// history grant: it was given under the previous authority.
func SetCommands(state State, commands authority.Commands) (Delta, error) {
	switch commands {
	case authority.NoCommands, authority.VerificationCommands, authority.WorkspaceCommands:
	default:
		return Delta{}, InputInvalid
	}
	if state.Computer.Commands == commands {
		return Delta{}, nil
	}
	next := authorize(state)
	next.Computer.Commands = commands
	next.Computer.Workspaces = each(next.Computer.Workspaces, func(w snapshot.Workspace) snapshot.Workspace {
		w.GitHistoryApproved = new(false)
		return w
	})
	next.Step = machineStep(next, "Verify workspace access after changing command authority.", "Add a read-only workspace.")
	return settle(state, next), nil
}

// SetPolicy changes the file-permission policy. It rewrites no restriction.
func SetPolicy(state State, policy authority.FilePolicy) (Delta, error) {
	if !policy.Valid() {
		return Delta{}, InputInvalid
	}
	if state.Computer.FilePolicy == policy {
		return Delta{}, nil
	}
	next := authorize(state)
	next.Computer.FilePolicy = policy
	next.Step = machineStep(next, "Verify folder access after changing file permissions.", "Add a folder.")
	return settle(state, next), nil
}

func machineStep(state State, verify, add string) snapshot.Readiness {
	configured := len(state.Computer.Workspaces) > 0
	needs := add
	if configured {
		needs = verify
	}
	step := changedAuthority(state.Step, needs)
	step.Configured = configured
	return step
}
