package handoff

import (
	"context"
	"crypto/sha256"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func (s *holder) bound(r handoff.Record) bool {
	b := r.Publication.Binding
	return b.ProfileID == s.roots.ProfileID && b.ParentRoot == s.roots.Parent.Identity && b.ChatRoot == s.roots.Chat.Identity
}
func (s *holder) scan(ctx context.Context) (*handoff.Head, int, []handoff.Record, error) {
	return s.scanEach(ctx, nil)
}

// scanEach shares the exact Load/Publish fences with read-only projections.
// The visitor sees validated records, but its output cannot be exposed until
// the complete chain, including the first missing step's inventory, is known.
func (s *holder) scanEach(ctx context.Context, visit func(handoff.Record) error) (*handoff.Head, int, []handoff.Record, error) {
	return s.scanFrom(ctx, s.disk.read, visit)
}

// scanFrom is scanEach over the given step reader.
func (s *holder) scanFrom(ctx context.Context, read func(context.Context, int) ([]byte, bool, error), visit func(handoff.Record) error) (*handoff.Head, int, []handoff.Record, error) {
	head := &handoff.Head{}
	history := []handoff.Record{}
	for index := 1; index <= maxSteps+1; index++ {
		raw, present, err := read(ctx, index)
		if err != nil || ctx.Err() != nil {
			return nil, 0, nil, s.uncertain()
		}
		if !present {
			return head, index, history, nil
		}
		if index > maxSteps {
			return nil, 0, nil, s.uncertain()
		}
		r, err := s.decode(raw)
		if err != nil || !s.follows(head, history, r) {
			return nil, 0, nil, s.uncertain()
		}
		if visit != nil {
			if err := visit(r); err != nil {
				return nil, 0, nil, err
			}
		}
		d := sha256.Sum256(raw)
		copy := handoff.CopyRecord(r)
		head = &handoff.Head{
			Record:               &copy,
			Digest:               d,
			EmptyRetirementChain: (head.Record == nil || head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0,
		}
		// Replay checks need only these immutable identity projections. Do not
		// retain every full retirement payload across the bounded chain scan.
		history = append(history, handoff.Record{
			Stage:       r.Stage,
			Publication: r.Publication,
			Consumption: r.Consumption,
		})
	}
	return nil, 0, nil, s.uncertain()
}

// Called only after record/transition validation. The independently scanned
// prefix, never a caller's head flag, decides cross-build compatibility.
func crossesBuild(r handoff.Record) bool {
	return r.Stage == handoff.Consumed && r.Consumption.NextBinding.BuildID != r.Publication.Binding.BuildID
}

// At cycle boundaries no old origin, host lifetime, child launch, successor
// attempt or generation may be reused, even after several successful cycles.
func reused(history []handoff.Record, r handoff.Record) bool {
	for _, old := range history {
		if r.Stage == handoff.Captured && old.Stage == handoff.Captured {
			a, b := old.Publication, r.Publication
			if a.HandoffID == b.HandoffID || a.Binding.BackendGeneration == b.Binding.BackendGeneration || a.Binding.HostLifetimeID == b.Binding.HostLifetimeID || a.Binding.ChildLaunchID == b.Binding.ChildLaunchID {
				return true
			}
		}
		if r.Stage == handoff.Consumed {
			if old.Stage == handoff.Captured && (old.Publication.Binding.HostLifetimeID == r.Consumption.NextBinding.HostLifetimeID || old.Publication.Binding.ChildLaunchID == r.Consumption.NextBinding.ChildLaunchID) {
				return true
			}
			if old.Stage == handoff.Captured && old.Publication.Binding.BackendGeneration == r.Consumption.Next.BackendGeneration {
				return true
			}
			if old.Stage == handoff.Consumed && (old.Consumption.Next.BackendGeneration == r.Consumption.Next.BackendGeneration || old.Consumption.AttemptID == r.Consumption.AttemptID) {
				return true
			}
		}
	}
	return false
}
func (r *Repo) LoadHandoff(ctx context.Context) (*handoff.Head, error) {
	if r == nil || r.owner == nil {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, _, _, err := s.scan(ctx)
	return h, err
}

// follows reports whether r may be the step after the validated prefix.
func (s *holder) follows(head *handoff.Head, history []handoff.Record, r handoff.Record) bool {
	return s.bound(r) && r.ValidateTransition(head.Record, head.Digest) == nil && (head.EmptyRetirementChain || !crossesBuild(r)) && !reused(history, r)
}
