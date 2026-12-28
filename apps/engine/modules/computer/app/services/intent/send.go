package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

var (
	errAuthorityUnavailable = errors.New("read_intent_authority_unavailable")
	errAuthorityCrossed     = errors.New("read_intent_authority_crossed")
)

// checkDisclosure is the early refusal ahead of a Send through the registered
// handle: it avoids dispatch IO when the captured route is already revoked.
// authorize below independently checks the final physical disclosure boundary.
func (c *preview) checkDisclosure(ctx context.Context) error {
	if c == nil || c.issuer == nil {
		return errAuthorityUnavailable
	}
	lease, err := c.issuer.Admit(ctx, authority.Read)
	if err != nil {
		return err
	}
	if lease.Binding() != taskBinding(c.binding, c.binding.TurnID) {
		return errAuthorityCrossed
	}
	return lease.WithSnapshot(ctx, c.binding.ParticipantID, disclosable)
}

// authorize is required by the promoted Chat turn, including callers that
// bypass the registered handle. The specialized current belongs to its exact
// known dispatch, not a positive ordinary admission reconstructed from IDs. The
// order is Access snapshot, activation fence, account grant, exact Send; the
// account facts are read before all of them. It takes no root gate.
func (c *preview) authorize(ctx context.Context, send peer.IntentSend) error {
	if c == nil || c.access == nil || c.activation == nil || c.issuer == nil || send == nil {
		return errAuthorityUnavailable
	}
	var admitted peer.CurrentTaskAdmission = send
	if c.account != nil {
		var err error
		admitted, err = c.account.Guard(ctx, send)
		if err != nil {
			return err
		}
	}
	issuer, err := c.issue(c.access, c.activation.Admission(c.fence, admitted), c.clock, c.seal.participant, c.seal.approval)
	if err != nil {
		return err
	}
	lease, err := issuer.Admit(ctx, authority.Read)
	if err != nil {
		return err
	}
	// The exact Chat capability supplies the current turn. Follow keeps the same
	// admitted task/participant ceiling but has a new turn and operation identity.
	// Never reconstruct a current turn from the original preview receipt.
	live := lease.Binding()
	if live.TurnID == "" || live != taskBinding(c.binding, live.TurnID) {
		return errAuthorityCrossed
	}
	return lease.WithSnapshot(ctx, c.binding.ParticipantID, disclosable)
}

// disclosable requires a present participant and approval.
func disclosable(snapshot port.AccessSnapshot) error {
	if snapshot.Participant == nil || snapshot.Approval == nil {
		return errAuthorityUnavailable
	}
	return nil
}

// taskBinding is the Computer correlation of one turn of a preview.
func taskBinding(b intent.Binding, turn string) authority.Binding {
	return authority.Binding{Identity: authority.Identity{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch}, ParticipantID: b.ParticipantID, TurnID: turn}
}
