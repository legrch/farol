package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
)

type answer struct {
	value *conversation.ObserveResponse
	err   error
}

func (a answer) Observe(context.Context, conversation.ObserveRequest) (*conversation.ObserveResponse, error) {
	return a.value, a.err
}

func TestObserveRequiresALiveAnswer(t *testing.T) {
	ctx := context.Background()
	changed := make(chan struct{})
	for _, unknown := range []bool{false, true} {
		p := Client{computer: answer{value: &conversation.ObserveResponse{OutcomeUnknown: unknown, Changed: changed}}}
		if got, until, err := p.Observe(ctx); err != nil || got != unknown || until != changed {
			t.Fatal(got, until, err)
		}
	}
	for _, a := range []answer{{}, {value: &conversation.ObserveResponse{}}, {err: errors.New("offline")}} {
		p := Client{computer: a}
		if _, until, err := p.Observe(ctx); err == nil || until != nil {
			t.Fatal(until, err)
		}
	}
}
