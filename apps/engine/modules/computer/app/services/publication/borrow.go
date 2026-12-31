package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// Identity reads the identity for the same root as WithCurrent.
func (b borrowed) Identity(ctx context.Context, q IdentityQuery) (*IdentityResult, error) {
	if b.s == nil {
		return nil, errDependencies
	}
	return b.s.Identity(ctx, q)
}

// Borrow returns the view of s.
func Borrow(s *Service) borrowed { return borrowed{s: s} }

// borrowed presents one Service as the root another owner borrows: a service
// may not import this one, so the composition root hands it this view. It adds
// no state and no gate of its own.
type borrowed struct{ s *Service }

var _ capability.IntentRoot = borrowed{}

// WithCurrent holds fence then state over one inspection. The inspector
// takes neither gate and performs no IO.
func (b borrowed) WithCurrent(_ context.Context, inspect func(rules.Current) error) error {
	s := b.s
	if s == nil {
		return errDependencies
	}
	if inspect == nil {
		return s.unavailable()
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	return inspect(rules.Current{Revision: s.activation.Revision, Active: s.activation.Active, Exhausted: s.activation.Exhausted,
		Withdrawing: s.activation.Withdrawing, Unknown: s.unknown, Known: s.known.Clone()})
}

func (b borrowed) held(q HeldQuery) HeldResult {
	out, err := b.s.Held(context.Background(), q)
	if err != nil {
		return HeldResult{}
	}
	return *out
}

// Known copies the record's identity and published approval; the caller holds
// the root state gate.
func (b borrowed) Known() (wire.Publication, authority.Approval, bool) {
	known := b.held(HeldQuery{State: true, Known: true}).Known
	if known == nil {
		return wire.Publication{}, authority.Approval{}, false
	}
	return known.Publication, known.Approval, true
}

// Acknowledged answers the publication in force at one Computer generation, for
// an open: a look, which the session's own lease checks again.
func (b borrowed) Acknowledged(ctx context.Context, generation uint64) (wire.Publication, error) {
	found, err := b.s.Published(ctx, PublishedQuery{Generation: generation})
	if err != nil {
		return wire.Publication{}, err
	}
	return found.Publication, nil
}

// Unknown is read with the root state gate held.
func (b borrowed) Unknown() bool { return b.held(HeldQuery{State: true}).Unknown }

// Retiring is read with the effects gate held.
func (b borrowed) Retiring() bool { return b.held(HeldQuery{Effects: true}).Retiring }

// Inactive is Service.Inactive.
func (b borrowed) Inactive(fence uint64) bool {
	out, err := b.s.Inactive(context.Background(), InactiveQuery{Fence: fence})
	return err == nil && out.Inactive
}

// Active is Service.Active.
func (b borrowed) Active(fence uint64) bool {
	out, err := b.s.Active(context.Background(), ActiveQuery{Fence: fence})
	return err == nil && out.Active
}

// Withdrawing is Service.Withdrawing.
func (b borrowed) Withdrawing() bool {
	out, err := b.s.Withdrawing(context.Background(), WithdrawingQuery{})
	return err != nil || out.Withdrawing
}

// AdmissionBarred is read by the claim set under the root state gate.
func (b borrowed) AdmissionBarred() bool { return b.s.admissionBarred }

// Admission is Service.admission.
func (b borrowed) Admission(fence uint64, current peer.CurrentTaskAdmission) peer.CurrentTaskAdmission {
	return b.s.admission(fence, current)
}

// Commit binds the admission installation to the same fence as publication.
func (b borrowed) Commit(fence uint64, activate bool, install func()) error {
	_, err := (committing{root: b.s, install: install}).Commit(context.Background(), CommitCommand{Fence: fence, Activate: activate})
	return err
}

// Poison is Service.Poison.
func (b borrowed) Poison() { _, _ = b.s.Poison(context.Background(), PoisonCommand{}) }
