package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Borrowed presents one Service as the root another owner borrows: a service
// may not import this one, so the composition root hands it this view. It adds
// no state and no gate of its own.
type Borrowed struct{ s *Service }

var _ capability.IntentRoot = Borrowed{}

// Borrow returns the view of s.
func Borrow(s *Service) Borrowed { return Borrowed{s: s} }

func (b Borrowed) held(q HeldQuery) HeldResult {
	out, err := b.s.Held(context.Background(), q)
	if err != nil {
		return HeldResult{}
	}
	return *out
}

// Known copies the record's identity and published approval; the caller holds
// the root state gate.
func (b Borrowed) Known() (connector.Publication, authority.Approval, bool) {
	known := b.held(HeldQuery{State: true, Known: true}).Known
	if known == nil {
		return connector.Publication{}, authority.Approval{}, false
	}
	return known.Publication, known.Approval, true
}

// Acknowledged answers the publication in force at one Computer generation, for
// an open: a look, which the session's own lease checks again.
func (b Borrowed) Acknowledged(ctx context.Context, generation uint64) (connector.Publication, error) {
	found, err := b.s.Published(ctx, PublishedQuery{Generation: generation})
	if err != nil {
		return connector.Publication{}, err
	}
	return found.Publication, nil
}

// Unknown is read with the root state gate held.
func (b Borrowed) Unknown() bool { return b.held(HeldQuery{State: true}).Unknown }

// Retiring is read with the effects gate held.
func (b Borrowed) Retiring() bool { return b.held(HeldQuery{Effects: true}).Retiring }

// Inactive is Service.Inactive.
func (b Borrowed) Inactive(fence uint64) bool {
	out, err := b.s.Inactive(context.Background(), InactiveQuery{Fence: fence})
	return err == nil && out.Inactive
}

// Active is Service.Active.
func (b Borrowed) Active(fence uint64) bool {
	out, err := b.s.Active(context.Background(), ActiveQuery{Fence: fence})
	return err == nil && out.Active
}

// Withdrawing is Service.Withdrawing.
func (b Borrowed) Withdrawing() bool {
	out, err := b.s.Withdrawing(context.Background(), WithdrawingQuery{})
	return err != nil || out.Withdrawing
}

// Admission is Service.Admission.
func (b Borrowed) Admission(fence uint64, current peer.CurrentTaskAdmission) peer.CurrentTaskAdmission {
	out, err := b.s.Admission(context.Background(), AdmissionQuery{Fence: fence, Current: current})
	if err != nil {
		return nil
	}
	return out.Admission
}

// Commit is Service.Commit.
func (b Borrowed) Commit(fence uint64, activate bool, install func()) error {
	_, err := b.s.Commit(context.Background(), CommitCommand{Fence: fence, Activate: activate, Install: install})
	return err
}

// Poison is Service.Poison.
func (b Borrowed) Poison() { _, _ = b.s.Poison(context.Background(), PoisonCommand{}) }
