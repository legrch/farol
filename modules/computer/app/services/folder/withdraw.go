package folder

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
	rules "github.com/legrch/farol/modules/computer/domain/folder"
	"github.com/legrch/farol/modules/computer/domain/settings"
	"github.com/legrch/farol/modules/computer/domain/snapshot"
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
	// Unmeasured are the folders that could not be measured. Their evidence
	// stays, and they hold nothing back.
	Unmeasured []string
}

// How long the launch check waits for all saved folders to be measured: under
// the desktop's wait for its answer, with time left for the write.
const measureLimit = 20 * time.Second

// How long a look is waited for before the next one starts beside it, so that a
// hung folder holds back no other.
const lookAlone = time.Second

// measurement is one look at a saved root. A call on a volume that hangs cannot
// be cancelled: its goroutine is left to wait, and a later check waits for that
// one instead of starting another. Its fields are read after over is closed.
type measurement struct {
	over     chan struct{}
	identity authority.RootIdentity
	// unmeasured is the failure of the identity, unreached of the path.
	unmeasured, unreached error
}

// measure is the look under way at a root, started where there is none.
func (s *Service) measure(root string) *measurement {
	s.mu.lock()
	defer s.mu.unlock()
	if under := s.measuring[root]; under != nil {
		return under
	}
	started := &measurement{over: make(chan struct{})}
	s.measuring[root] = started
	go func() {
		started.identity, started.unmeasured = s.deps.Roots.Identity(root)
		if started.unmeasured == nil {
			started.unreached = s.deps.Roots.Reachable(root)
		}
		s.mu.lock()
		defer s.mu.unlock()
		delete(s.measuring, root)
		close(started.over)
	}()
	return started
}

// ended waits for the look and reports whether it ended within ctx.
func (m *measurement) ended(ctx context.Context) bool {
	select {
	case <-m.over:
	case <-ctx.Done():
	}
	select {
	case <-m.over:
		return true
	default:
		return false
	}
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

// Withdraw measures every bound folder, all of them within one bound, and then
// makes one change for the ones that are no longer there, or are now reached
// through a link. A changed device or inode at the same path keeps the check,
// and so does a failed or unfinished measurement, which proves nothing. It never
// retries and never reads a failed withdrawal as anything else: the caller must
// then not resume.
func (s *Service) Withdraw(ctx context.Context, command WithdrawCommand) (*WithdrawResult, error) {
	out := &WithdrawResult{}
	state, shown := s.state(ctx)
	if !shown {
		out.Outcome = refused(rules.CodeUnavailable)
		return out, nil
	}
	// The looks have their own bound, not the caller's: a caller that has gone
	// changes nothing of what is found.
	waiting, stop := s.deps.WithTimeout(context.WithoutCancel(ctx), measureLimit)
	defer stop()
	looks := s.lookAt(waiting, state.Computer.Workspaces)
	var found []settings.Observation
	for _, w := range state.Computer.Workspaces {
		if w.RootIdentity == nil {
			continue
		}
		look, drift := looks[w.WorkspaceID], rules.Unmeasured
		var err error
		switch {
		case !look.ended(waiting):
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
			found = append(found, settings.Observation{WorkspaceID: w.WorkspaceID, Root: w.Root, RootIdentity: *w.RootIdentity,
				AccessCheck: w.AccessCheck, Verified: state.Step.Verified})
		case err != nil:
			out.Unmeasured = append(out.Unmeasured, w.WorkspaceID)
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
		kept, cancel := s.kept(ctx)
		defer cancel()
		recorded := s.deps.Records.Withdraw(kept, found, command.Facts.Closed)
		out.Outcome = passed(recorded)
		out.Settled = recorded.Status == Done
		out.Withdrawn = out.Settled
	}
	return out, nil
}
