package conversation

import (
	"context"
	"errors"
	"testing"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
)

type answer struct {
	value *conversationpeer.ObserveResponse
	err   error
}

func (a answer) Observe(context.Context, conversationpeer.ObserveRequest) (*conversationpeer.ObserveResponse, error) {
	return a.value, a.err
}

func TestObserveRequiresALiveAnswer(t *testing.T) {
	ctx := context.Background()
	changed := make(chan struct{})
	for _, unknown := range []bool{false, true} {
		p := Client{computer: answer{value: &conversationpeer.ObserveResponse{
			OutcomeUnknown: unknown,
			Changed:        changed,
		}}}
		if observeResult, err := p.Observe(ctx); err != nil || observeResult.Unknown != unknown || observeResult.Changed != changed {
			t.Fatal(observeResult, err)
		}
	}
	for _, a := range []answer{{}, {value: &conversationpeer.ObserveResponse{}}, {err: errors.New("offline")}} {
		p := Client{computer: a}
		if observeResult, err := p.Observe(ctx); err == nil || observeResult != nil {
			t.Fatal(observeResult, err)
		}
	}
}
