package retirement_test

import (
	"context"
	"sync"
	"testing"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"

	"github.com/legrch/farol/apps/engine/boot/container"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type unheldSession struct {
	*testing.T
}

func (unheldSession) Interrupted() bool {
	return true
}

func (u unheldSession) Session(context.Context) error {
	u.Fatal("unheld claim reached drain")
	return nil
}

// The status read is serialized and carries no operation. The close claims its
// one attempt only for a well formed request with an operation identity, and
// keeps it when the drain is unconfirmed.
func TestFreshRoutesClaimOnlyAWellFormedClose(t *testing.T) {
	service := sessionsvc.New(sessionsvc.Deps{
		Gate:    new(sync.Mutex),
		Claim:   &freshrepo.Repo{},
		History: unheldSession{t},
		Drain:   unheldSession{t},
	})
	open := func() map[string]envelope.Method {
		methods, err := invocation.Open(container.SessionCalls(true, service))
		if err != nil {
			t.Fatal(err)
		}
		return methods
	}
	methods := open()
	status, closing := methods["core.fresh.status"], methods["core.fresh.close"]
	if len(methods) != 2 || status.Concurrent || !closing.Concurrent {
		t.Fatal("fresh routes", len(methods), status.Concurrent, closing.Concurrent)
	}
	for _, request := range []envelope.Request{{
		OperationID: "operation",
		Body:        []byte(`{}`),
	}, {Body: []byte(`{"extra":true}`)}} {
		out, err := status.Handle(context.Background(), request)
		if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal("status admitted", out, err)
		}
	}
	out, err := status.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
	if err != nil || out.Status != "ok" || out.Code != "" || string(out.Data) != `{"interruptedCommand":true}` {
		t.Fatal("status", out, err)
	}
	refused := func(request envelope.Request) {
		t.Helper()
		out, err := closing.Handle(context.Background(), request)
		if err != nil || out.Status != "refused" || out.Code != "FRESH_SESSION_CLOSE_REFUSED" || out.Data != nil {
			t.Fatal("close admitted", string(request.Body), out, err)
		}
	}
	refused(envelope.Request{Body: []byte(`{}`)})
	refused(envelope.Request{
		OperationID: "operation",
		Body:        []byte(`{"extra":true}`),
	})
	// No claim is held, so the drain stops at its first check.
	out, err = closing.Handle(context.Background(), envelope.Request{
		OperationID: "operation",
		Body:        []byte(`{}`),
	})
	if err != nil || out.Status != "unknown" || out.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" || out.Data != nil {
		t.Fatal("unconfirmed drain", out, err)
	}
	refused(envelope.Request{
		OperationID: "later",
		Body:        []byte(`{}`),
	})
	refused(envelope.Request{
		OperationID: "later",
		Body:        []byte(`{}`),
	})
	// A new method map is the same one attempt.
	closing = open()["core.fresh.close"]
	refused(envelope.Request{
		OperationID: "rebuilt",
		Body:        []byte(`{}`),
	})
}
