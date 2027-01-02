package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

const drifted = "Farol withdrew a folder check because that folder no longer matches the one you approved. Check each folder; remove and add again any that keeps refusing, then connect."

// Observation is a folder found not to match its saved binding, with the saved
// root, identity and evidence the finding was made against.
type Observation struct {
	WorkspaceID  string
	Root         string
	RootIdentity authority.RootIdentity
	AccessCheck  *snapshot.AccessCheck
	Verified     *snapshot.Verification
}

// Evidence captures the binding and both checks a withdrawal may clear.
// An unbound folder has no evidence to withdraw.
func (s State) Evidence(w *snapshot.Workspace) *Observation {
	if w == nil || w.RootIdentity == nil {
		return nil
	}
	return &Observation{
		WorkspaceID:  w.WorkspaceID,
		Root:         w.Root,
		RootIdentity: *w.RootIdentity,
		AccessCheck:  w.AccessCheck,
		Verified:     s.Step.Verified,
	}
}

func (o *Observation) matches(w *snapshot.Workspace) bool {
	return o != nil && w != nil && o.WorkspaceID == w.WorkspaceID && o.Root == w.Root &&
		w.RootIdentity != nil && *w.RootIdentity == o.RootIdentity &&
		next(w.AccessCheck, o.AccessCheck, equal[snapshot.AccessCheck]) == nil
}

// Runtime is the state of the saved connector runtime; empty when none is saved.
type Runtime string

const (
	NoRuntime          Runtime = ""
	RuntimeReady       Runtime = "ready"
	RuntimeUnreachable Runtime = "unreachable"
	RuntimeUnknown     Runtime = "outcome_unknown"
)

// ConnectorRuntime is what withdrawal needs to know about the connector record.
type ConnectorRuntime struct {
	Runtime Runtime
	// ConnectUnknown says the connect step holds an unknown outcome.
	ConnectUnknown bool
}

// Withdraw only reduces authority after folders drifted: their checks, the
// connector runtime that carried the grant and a verification of one of them.
// It never rebinds, and it keeps each approval and ID. It applies only while
// the saved values are those the observation was made against, so a newer check
// is never erased by an older finding.
func Withdraw(state State, observations []Observation, connector ConnectorRuntime) (Delta, error) {
	if len(observations) == 0 {
		return Delta{}, domain.ErrSettingsInput
	}
	ids := map[string]bool{}
	checked := false
	for _, o := range observations {
		current := state.Folder(o.WorkspaceID)
		if !o.matches(current) ||
			next(state.Step.Verified, o.Verified, sameVerification) != nil {
			return Delta{}, domain.ErrRootChanged
		}
		ids[o.WorkspaceID] = true
		checked = checked || current.AccessCheck != nil
	}
	verified := state.Step.Verified
	verifiedDrifted := verified != nil && verified.WorkspaceID != nil && ids[*verified.WorkspaceID]
	needs := state.Step.NeedsAction
	if !verifiedDrifted && !checked && connector.Runtime == NoRuntime &&
		state.Step.Reachable == snapshot.ReachUnknown && needs != nil && *needs == drifted {
		return Delta{}, nil
	}
	// Dropping the runtime must not erase what is still unknown about it.
	if connector.Runtime != NoRuntime &&
		(connector.Runtime == RuntimeUnknown || connector.ConnectUnknown) {
		return Delta{}, domain.ErrSettingsConnectorUnknown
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
