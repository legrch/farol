package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Renewal joins one live connector slot to the publication it renews: the
// slot's owner admission, the publication and host the slot is bound to and
// its execution ceiling. Its pointer identity is the attached renewal.
type Renewal struct {
	Owner       peer.CurrentTaskAdmission
	Publication wire.Publication
	Host        connector.Host
	Seal        connector.ExecutionCeiling
}

// Renewals are the renewal scopes of one connector slot: the one its route was
// built with, and the same once the slot started.
type Renewals struct{ Built, Renewal *Renewal }

// renewing is the root with one renewal bound to a call. The renewal holds a
// live owner admission, so no command carries it.
type renewing struct {
	s       *Capability
	renewal *Renewal
	slot    *Renewals // set only when attaching a started slot
}

// For binds renewal to s. A nil renewal names none.
func For(s *Capability, renewal *Renewal) renewing {
	return renewing{s: s, renewal: renewal}
}

// BeforeAdmission refreshes the exact renewal bound to the connector slot.
func (r renewing) BeforeAdmission(ctx context.Context) error {
	_, err := r.s.refreshOnce(ctx, refreshCommand{}, r.renewal)
	return err
}

// renew is one proactive renewal attempt of the bound renewal, bounded to five
// seconds.
func (r renewing) renew(ctx context.Context) error {
	_, err := r.s.refreshOnce(ctx, refreshCommand{Bound: 5 * time.Second}, r.renewal)
	return err
}

// attach replaces the attached renewal with the bound one under R and records
// the swap on the slot under the same gate; a nil bound renewal detaches.
func (r renewing) attach() {
	s := r.s
	s.state.Lock()
	defer s.state.Unlock()
	s.renewal = r.renewal
	if r.slot != nil {
		r.slot.Renewal = r.renewal
	}
}

// A closing slot cannot detach the renewal of a later slot.
func (s *Capability) detachRenewal(slot *Renewals) {
	s.state.Lock()
	defer s.state.Unlock()
	if s.renewal == slot.Renewal {
		s.renewal = nil
	}
}
