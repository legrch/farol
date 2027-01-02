package intent

import (
	"context"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/admission"
)

// send is one live dispatch capability: the Computer admission projection and
// the account facts of the same Send.
type send struct {
	*admissionpeer.ChatSend
	current *conversationpeer.SendCurrent
}

var _ peerport.IntentSend = (*send)(nil)

// AccountSnapshot copies the facts the Send was verified with.
func (s *send) AccountSnapshot(ctx context.Context) (*peerport.IntentObservation, error) {
	v, err := s.current.AccountSnapshot(ctx)
	if err != nil || v == nil {
		return nil, err
	}
	return &peerport.IntentObservation{
		State:            v.State,
		Source:           v.Source,
		PrincipalKey:     v.PrincipalKey,
		ObservedAtMillis: v.ObservedAtMillis,
		ExpiresAtMillis:  v.ExpiresAtMillis,
	}, nil
}
