package folder

import (
	"context"

	rules "github.com/legrch/farol/modules/computer/domain/folder"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// WithdrawCommand is the check of the saved folders at launch.
type WithdrawCommand struct{ Facts Facts }

// WithdrawResult is its answer.
type WithdrawResult struct {
	Outcome
	// Settled says no vanished folder kept its evidence: a connector may resume.
	Settled bool
	// Drifts are the folders that no longer compare with their saved pair, in
	// their saved order.
	Drifts []rules.Drift
	// Vanished counts the folders found gone and Withdrawn says they lost their
	// evidence.
	Vanished  int
	Withdrawn bool
}

// Withdraw measures every bound folder and then makes one change for the ones
// that are no longer there, or are now reached through a link. A changed device
// or inode at the same path keeps the check. It never retries and never reads a
// failed withdrawal as anything else: the caller must then not resume.
func (s *Service) Withdraw(ctx context.Context, command WithdrawCommand) (*WithdrawResult, error) {
	out := &WithdrawResult{}
	state, shown := s.state(ctx)
	if !shown {
		out.Outcome = refused(rules.CodeUnavailable)
		return out, nil
	}
	var found []settings.Observation
	for _, w := range state.Computer.Workspaces {
		if w.RootIdentity == nil {
			continue
		}
		identity, present := s.deps.Roots.Identity(w.Root)
		drift := rules.Unmeasured
		if present {
			drift = rules.Classify(w.RootIdentity, &identity)
		}
		if drift != rules.Same {
			out.Drifts = append(out.Drifts, drift)
		}
		if !present || !s.deps.Roots.Reachable(w.Root) {
			found = append(found, settings.Observation{WorkspaceID: w.WorkspaceID, Root: w.Root, RootIdentity: *w.RootIdentity,
				AccessCheck: w.AccessCheck, Verified: state.Step.Verified})
		}
	}
	out.Vanished = len(found)
	switch {
	case len(found) == 0:
		out.Outcome, out.Settled, out.Withdrawn = done(), true, true
	// Quit may have closed admission, and a connector or an Agent may carry the
	// approval: then the settings are left alone.
	case command.Facts.Closed:
		out.Outcome = refused(rules.CodeAuthority)
	case command.Facts.Agent || s.running(command.Facts):
		out.Outcome = refused(rules.CodeConnector)
	default:
		recorded := s.deps.Records.Withdraw(context.WithoutCancel(ctx), found, command.Facts.Closed)
		out.Outcome = passed(recorded)
		out.Settled = recorded.Status == Done
		out.Withdrawn = out.Settled
	}
	return out, nil
}
