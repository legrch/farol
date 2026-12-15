package session

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/connector"
)

// ObserveVerificationQuery observes the current slot's verification state.
// Slot is the connector socket's own slot; it is nil for the trusted host
// observation, which observes whatever slot is current. Binding must equal
// the slot's binding. A public MCP status call may carry the original
// bounded CheckID; the socket can observe but never choose or replace the
// Go-owned expectation.
type ObserveVerificationQuery struct {
	Slot    SlotHandle
	Binding connector.Binding
	CheckID *string
}

// ObserveVerificationResult is the disclosed state the slot's edge built and
// the check ID the observation reports, nil when none.
type ObserveVerificationResult struct {
	Disclosure port.VerificationDisclosure
	CheckID    *string
}

// ObserveVerification discloses the current slot's verification under one
// catalogue lease and, only after a successful disclosure, applies the
// status acknowledgement rule: the slot's own socket may acknowledge its
// armed check, the host observation never does.
func (s *Service[A]) ObserveVerification(ctx context.Context, q ObserveVerificationQuery) (*ObserveVerificationResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	// A present current slot is compared with the handle by identity: a
	// socket stays bound to the slot that published it.
	if slot == nil || q.Slot != nil && SlotHandle(slot) != q.Slot || slot.closing || slot.startupUncertain ||
		q.Binding != slot.opened.Endpoint.Binding || s.verifier == nil {
		return nil, s.unavailable()
	}
	lease, err := s.verifier.AdmitVerification(ctx, slot.attachment, true)
	if err != nil {
		return nil, err
	}
	disclosure, err := s.verifier.Disclose(ctx, slot.attachment, lease, slot.opened.Endpoint.Binding, slot.opened.Execution)
	if err != nil {
		return nil, err
	}
	acknowledge, echo := connector.ObserveStatus(slot.expectedStatusCheckID, slot.statusCheckID, slot.statusSendRecorded, q.Slot != nil, q.CheckID)
	if acknowledge {
		slot.statusCheckID = slot.expectedStatusCheckID
	}
	return &ObserveVerificationResult{Disclosure: disclosure, CheckID: echo}, nil
}
