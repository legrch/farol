package publication

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Renewal joins one live connector slot to the publication it renews: the
// slot's owner admission, the publication and host the slot is bound to and
// its execution ceiling. Its pointer identity is the attached renewal.
type Renewal struct {
	Owner       peerport.CurrentTaskAdmission
	Publication identity.Publication
	Host        connector.Host
	Seal        connector.ExecutionCeiling
	// A nil projection uses the owner's whole approval.
	Projection capabilityport.ApprovalProjection
}

func (r *Renewal) matchesApproval(raw *authority.Approval) bool {
	current := project(r.Projection, raw)
	return current != nil && authority.SameApprovalPolicy(*current, r.Seal.Approval)
}

// Renewals are the renewal scopes of one connector slot: the one its route was
// built with, and the same once the slot started.
type Renewals struct {
	Built   *Renewal
	Renewal *Renewal
}

// renewals holds one current scope per client. The caller holds R.
type renewals struct {
	chatGPT     *Renewal
	claudeLocal *Renewal
}

func (r *renewals) get(client identity.Client) *Renewal {
	switch client {
	case identity.ChatGPT:
		return r.chatGPT
	case identity.ClaudeLocal:
		return r.claudeLocal
	default:
		return nil
	}
}

func (r *renewals) set(client identity.Client, scope *Renewal) {
	switch client {
	case identity.ChatGPT:
		r.chatGPT = scope
	case identity.ClaudeLocal:
		r.claudeLocal = scope
	}
}

func (r *renewals) detach(scope *Renewal) {
	if scope != nil && r.get(scope.Host.Client) == scope {
		r.set(scope.Host.Client, nil)
	}
}

// renewing is the root with one renewal bound to a call. The renewal holds a
// live owner admission, so no command carries it.
type renewing struct {
	s       *Capability
	renewal *Renewal
	slot    *Renewals // set only when attaching a started slot
}

// For binds renewal to s. A nil renewal names none.
func For(s *Capability, renewal *Renewal) renewing {
	return renewing{
		s:       s,
		renewal: renewal,
	}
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

// attach records the started slot and its client's renewal together under R.
func (r renewing) attach() {
	s := r.s
	s.state.Lock()
	defer s.state.Unlock()
	if r.renewal == nil {
		s.renewals.detach(r.slot.Renewal)
		r.slot.Renewal = nil
		return
	}
	if !r.renewal.Host.Client.Valid() {
		return
	}
	s.renewals.set(r.renewal.Host.Client, r.renewal)
	r.slot.Renewal = r.renewal
}

// A closing slot cannot detach the renewal of a later slot.
func (s *Capability) detachRenewal(slot *Renewals) {
	s.state.Lock()
	defer s.state.Unlock()
	s.renewals.detach(slot.Renewal)
}
