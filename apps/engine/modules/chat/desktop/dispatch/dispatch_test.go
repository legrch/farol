package dispatch

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	"github.com/legrch/farol/pkg/envelope"
)

type sending struct {
	asked string
	sent  bool
	err   error
}

func (s *sending) Send(_ context.Context, cmd service.SendCommand) (*service.SendResult, error) {
	s.asked = cmd.Handle
	return &service.SendResult{Sent: s.sent}, s.err
}

func call(owner Owner, operation, body string) (*envelope.Outcome, error) {
	return Methods(owner)["chat.conversation.dispatch"].Handle(context.Background(), envelope.Request{OperationID: operation, Body: []byte(body)})
}

func TestTheNamedTurnIsSentOffTheReader(t *testing.T) {
	if !Methods(nil)["chat.conversation.dispatch"].Concurrent {
		t.Fatal("the page's answers need the reader")
	}
	for sent, data := range map[bool]string{true: `{"sent":true}`, false: `{"sent":false}`} {
		owner := &sending{sent: sent}
		out, err := call(owner, "op", `{"handleId":"turn"}`)
		if err != nil || out.Status != "ok" || string(out.Data) != data || owner.asked != "turn" {
			t.Fatal(out, err, owner.asked)
		}
	}
}

func TestAFailureStaysUnknownAndABadCallAsksNothing(t *testing.T) {
	lost := errors.New("lost")
	owner := &sending{err: lost}
	if out, err := call(owner, "op", `{"handleId":"turn"}`); out != nil || err != lost {
		t.Fatal(out, err)
	}
	owner.asked = ""
	for operation, body := range map[string]string{"": `{"handleId":"turn"}`, "op": `{"handleId":"turn","deadlineMillis":"1"}`} {
		if out, err := call(owner, operation, body); err != nil || out.Status != "refused" || owner.asked != "" {
			t.Fatal(out, err)
		}
	}
}

func TestATurnThatNoBrowserWasGivenIsRefused(t *testing.T) {
	out, err := call(&sending{err: client.ErrNotHandedOut}, "op", `{"handleId":"turn"}`)
	if err != nil || out.Status != "refused" || out.Code != "CHAT_LIFECYCLE_UNAVAILABLE" {
		t.Fatal(out, err)
	}
}
