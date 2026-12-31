package folder

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// WithdrawCommand checks the saved folders at launch.
type WithdrawCommand struct{}

// WithdrawResult is its answer.
type WithdrawResult struct {
	connector.Outcome
	// Settled says no vanished folder kept its evidence: a connector may resume.
	Settled bool
	// Drifts are the folders that no longer compare with their saved pair, in
	// their saved order.
	Drifts []rules.Drift
	// Vanished counts the folders found gone and Withdrawn says they lost their
	// evidence.
	Vanished  int
	Withdrawn bool
	// Unmeasured are the folders that could not be measured. Their evidence
	// stays, and they hold nothing back.
	Unmeasured []string
}

// Withdraw measures every bound folder, all of them within one bound, and then
// makes one change for the ones that are no longer there, or are now reached
// through a link. It holds the authority from before the first look to the end of
// the change, and where another holds it nothing is looked at. A changed device or
// inode at the same path keeps the check, and so does a failed or unfinished
// measurement, which proves nothing. It never retries and never reads a failed
// withdrawal as anything else: the caller must then not resume.
func (w withdrawal) Withdraw(ctx context.Context, _ WithdrawCommand) (*WithdrawResult, error) {
	s := w.folders
	out := &WithdrawResult{}
	release, held := s.deps.Authority.HoldChange(ctx)
	if !held {
		out.Outcome = connector.Declined(rules.CodeAuthority)
		return out, nil
	}
	defer release()
	facts := w.facts()
	state, shown := s.state(ctx)
	if !shown {
		out.Outcome = connector.Declined(rules.CodeUnavailable)
		return out, nil
	}
	// The looks end with the caller, so that a Quit does not wait for a volume that
	// hangs: a folder that was not measured keeps its check.
	waiting, stop := s.deps.WithTimeout(ctx, rules.ReadLimit)
	defer stop()
	looks := s.lookAt(waiting, state.Computer.Workspaces)
	var found []settings.Observation
	for _, w := range state.Computer.Workspaces {
		evidence := state.Evidence(&w)
		if evidence == nil {
			continue
		}
		look, drift := looks[w.WorkspaceID], rules.Unmeasured
		var err error
		switch {
		case !s.awaited(waiting, look.reading):
			err = waiting.Err()
		case look.unmeasured != nil:
			err = look.unmeasured
		default:
			drift, err = rules.Classify(w.RootIdentity, &look.identity), look.unreached
		}
		if drift != rules.Same {
			out.Drifts = append(out.Drifts, drift)
		}
		switch {
		case errors.Is(err, repo.RootGone):
			found = append(found, *evidence)
		case err != nil:
			out.Unmeasured = append(out.Unmeasured, w.WorkspaceID)
		}
	}
	out.Vanished = len(found)
	switch {
	case len(found) == 0:
		out.Outcome, out.Settled, out.Withdrawn = connector.Succeeded(), true, true
	// Quit may have closed admission, and a connector may carry the approval:
	// then the settings are left alone.
	case facts.Closed:
		out.Outcome = connector.Declined(rules.CodeAuthority)
	case s.running(facts):
		out.Outcome = connector.Declined(rules.CodeConnector)
	default:
		kept, cancel := s.kept(ctx)
		defer cancel()
		recorded := s.deps.Records.Withdraw(kept, found, facts.Closed)
		out.Outcome = recorded.Outcome()
		out.Settled = recorded.Status == connector.RecordDone
		out.Withdrawn = out.Settled
	}
	return out, nil
}

// For binds the desktop facts for one launch. The withdrawal reads them
// only after taking the authority, so that no start begins after the read.
func For(s *Service, facts func() rules.Facts) withdrawal {
	return withdrawal{folders: s, facts: facts}
}

type withdrawal struct {
	folders *Service
	facts   func() rules.Facts
}

// How long a look is waited for before the next one starts beside it, so that a
// hung folder holds back no other.
const lookAlone = time.Second

// measurement is one look at a saved root. A later check waits for the one under
// way instead of starting another. Its fields are read after it is over.
type measurement struct {
	*reading
	identity authority.RootIdentity
	// unmeasured is the failure of the identity, unreached of the path.
	unmeasured, unreached error
}

// measure is the look under way at a root, started where there is none. None is
// started beside another read of the root that hangs: that look is over at once
// and has measured nothing.
func (s *Service) measure(root string) *measurement {
	s.mu.lock()
	defer s.mu.unlock()
	if under := s.measuring[root]; under != nil {
		return under
	}
	started := &measurement{}
	if s.hangs(root) {
		over := make(chan struct{})
		close(over)
		started.reading, started.unmeasured = &reading{root: root, over: over}, errNotRead
		return started
	}
	s.measuring[root] = started
	started.reading = s.begin(root, func() {
		started.identity, started.unmeasured = s.deps.Roots.Identity(root)
		if started.unmeasured == nil {
			started.unreached = s.deps.Roots.Reachable(root)
		}
	}, func() { delete(s.measuring, root) })
	return started
}

// lookAt starts one look at each bound folder, in their saved order: the next
// once the one before has ended or has been waited for alone.
func (s *Service) lookAt(ctx context.Context, folders []snapshot.Workspace) map[string]*measurement {
	looks := map[string]*measurement{}
	for _, w := range folders {
		if w.RootIdentity == nil {
			continue
		}
		looks[w.WorkspaceID] = s.measure(w.Root)
		alone, stop := s.deps.WithTimeout(ctx, lookAlone)
		looks[w.WorkspaceID].ended(alone)
		stop()
	}
	return looks
}
