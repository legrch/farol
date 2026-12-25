package settings

import (
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// advance moves the approval generation when fresh evidence changed what the
// owner settings approve, and carries the evidence of the current generation
// forward with it. Renewing evidence that changes nothing leaves every existing
// approval valid. Evidence already stale stays stale.
func advance(before, after State) State {
	if authority.SameApprovalPolicy(policy(before), policy(after)) {
		return after
	}
	previous := before.Computer.Generation
	generation := previous + 1
	after.Computer.Generation = generation
	after.Computer.Workspaces = each(after.Computer.Workspaces, func(w snapshot.Workspace) snapshot.Workspace {
		if w.AccessCheck != nil && w.AccessCheck.ComputerGeneration == previous {
			check := *w.AccessCheck
			check.ComputerGeneration = generation
			w.AccessCheck = &check
		}
		return w
	})
	if verified := after.Step.Verified; verified != nil && verified.ConfigRevision == previous {
		renewed := *verified
		renewed.ConfigRevision = generation
		after.Step.Verified = &renewed
	}
	return after
}

// policy is what the state approves at a fixed moment, so only expiry is left
// out of the comparison.
func policy(state State) authority.Approval {
	return approval.Derive(state.Computer, state.Step, time.Unix(0, 0)).Approval
}

// each maps the folders into a new list, leaving the given one as it was.
func each(workspaces []snapshot.Workspace, change func(snapshot.Workspace) snapshot.Workspace) []snapshot.Workspace {
	out := slices.Clone(workspaces)
	for i := range out {
		out[i] = change(out[i])
	}
	return out
}
