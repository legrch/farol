package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

const drifted = "Farol withdrew a folder check because that folder no longer matches the one you approved. Check each folder; remove and add again any that keeps refusing, then connect."

// Observation is a folder found not to match its saved binding, with the saved
// root, identity and evidence the finding was made against.
type Observation struct {
	WorkspaceID, Root string
	RootIdentity      authority.RootIdentity
	AccessCheck       *snapshot.AccessCheck
	Verified          *snapshot.Verification
}

// Runtime is the state of the saved connector runtime; empty when none is saved.
type Runtime string

const (
	NoRuntime          Runtime = ""
	RuntimeReady       Runtime = "ready"
	RuntimeUnreachable Runtime = "unreachable"
	RuntimeUnknown     Runtime = "outcome_unknown"
)

// Connector is what withdrawal needs to know about the connector record.
type Connector struct {
	Runtime Runtime
	// ConnectUnknown says the connect step holds an unknown outcome, and
	// AppPending that an app check which may have been sent holds it.
	ConnectUnknown, AppPending bool
}

// Withdraw only reduces authority after folders drifted: their checks, the
// connector runtime that carried the grant and a verification of one of them.
// It never rebinds, and it keeps each approval and ID. It applies only while
// the saved values are those the observation was made against, so a newer check
// is never erased by an older finding.
func Withdraw(state State, observations []Observation, connector Connector) (Delta, error) {
	if len(observations) == 0 {
		return Delta{}, InputInvalid
	}
	ids := map[string]bool{}
	for _, o := range observations {
		current := find(state.Computer, o.WorkspaceID)
		if current == nil || current.Root != o.Root ||
			current.RootIdentity == nil || *current.RootIdentity != o.RootIdentity ||
			next(current.AccessCheck, o.AccessCheck, equal[snapshot.AccessCheck]) != nil ||
			next(state.Step.Verified, o.Verified, sameVerification) != nil {
			return Delta{}, RootChanged
		}
		ids[o.WorkspaceID] = true
	}
	verified := state.Step.Verified
	verifiedDrifted := verified != nil && verified.WorkspaceID != nil && ids[*verified.WorkspaceID]
	checked := slices.ContainsFunc(state.Computer.Workspaces, func(w snapshot.Workspace) bool {
		return ids[w.WorkspaceID] && w.AccessCheck != nil
	})
	needs := state.Step.NeedsAction
	if !verifiedDrifted && !checked && connector.Runtime == NoRuntime &&
		state.Step.Reachable == snapshot.ReachUnknown && needs != nil && *needs == drifted {
		return Delta{}, nil
	}
	// Dropping the runtime must not erase what is still unknown about it.
	if connector.Runtime != NoRuntime &&
		(connector.Runtime == RuntimeUnknown || connector.ConnectUnknown && !connector.AppPending) {
		return Delta{}, ConnectorUnknown
	}
	after := revise(state)
	after.Computer.Workspaces = each(after.Computer.Workspaces, func(w snapshot.Workspace) snapshot.Workspace {
		if ids[w.WorkspaceID] {
			w.AccessCheck = nil
		}
		return w
	})
	if verifiedDrifted {
		after.Step.Verified = nil
	}
	after.Step.NeedsAction, after.Step.Reachable = new(drifted), snapshot.ReachUnknown
	delta := settle(state, advance(state, after))
	delta.DropRuntime = connector.Runtime != NoRuntime
	return delta, nil
}
