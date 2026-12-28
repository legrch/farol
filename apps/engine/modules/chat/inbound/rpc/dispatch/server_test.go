package dispatch

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

type sender struct {
	asked string
	sent  bool
	err   error
}

func (s *sender) Send(_ context.Context, cmd service.SendCommand) (*service.SendResult, error) {
	s.asked = cmd.Handle
	return &service.SendResult{Sent: s.sent}, s.err
}

// served is the method over owner, opened as boot does.
func served(t *testing.T, owner Owner) envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.DispatchServiceSendProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)["chat.conversation.dispatch"]
}

func call(t *testing.T, owner Owner, operation, body string) (*envelope.Outcome, error) {
	t.Helper()
	return served(t, owner).Handle(t.Context(), envelope.Request{OperationID: operation, Body: []byte(body)})
}

func TestATurnThatNoBrowserWasGivenIsRefused(t *testing.T) {
	out, err := call(t, &sender{err: client.ErrNotHandedOut}, "op", `{"handleId":"turn"}`)
	if err != nil || out.Status != "refused" || out.Code != "CHAT_LIFECYCLE_UNAVAILABLE" {
		t.Fatal(out, err)
	}
}

// An earlier call may have sent the turn, so this one says nothing of it.
func TestACallerThatLeftIsToldNothing(t *testing.T) {
	owner := &sender{sent: true}
	ctx, leave := context.WithCancel(t.Context())
	leave()
	out, err := served(t, owner).Handle(ctx, envelope.Request{OperationID: "op", Body: []byte(`{"handleId":"turn"}`)})
	if out != nil || err == nil || owner.asked != "" {
		t.Fatal(out, err, owner.asked)
	}
}
