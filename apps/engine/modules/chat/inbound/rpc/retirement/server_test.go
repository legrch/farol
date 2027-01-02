package retirement

import (
	"cmp"
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	retirementsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// owner answers both steps and records what reached it.
type owner struct {
	prepared     []retirementsvc.PrepareRetirementCommand
	acknowledged []retirementsvc.AcknowledgeRetirementCommand
	err          error
	// published replaces the handoff ID of a publication.
	published string
}

func (o *owner) PrepareRetirement(_ context.Context, cmd retirementsvc.PrepareRetirementCommand) (*retirementsvc.PrepareRetirementResult, error) {
	o.prepared = append(o.prepared, cmd)
	if o.err != nil {
		return nil, o.err
	}
	out := &retirementsvc.PrepareRetirementResult{}
	out.Publication.HandoffID, out.Publication.ReceiptDigest = cmp.Or(o.published, cmd.HandoffID), [32]byte{1}
	return out, nil
}

func (o *owner) AcknowledgeRetirement(_ context.Context, cmd retirementsvc.AcknowledgeRetirementCommand) (*retirementsvc.AcknowledgeRetirementResult, error) {
	o.acknowledged = append(o.acknowledged, cmd)
	if o.err != nil {
		return nil, o.err
	}
	return &retirementsvc.AcknowledgeRetirementResult{Digest: [32]byte{2}}, nil
}

var exactDigest = "01" + strings.Repeat("0", 62)

// served are the methods over o, opened as boot does.
func served(t *testing.T, o *owner) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(o).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.RetirementServicePrepareProcedure, chatv1connect.RetirementServiceAcknowledgeProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func call(t *testing.T, o *owner, name string, request envelope.Request) *envelope.Outcome {
	t.Helper()
	out, err := served(t, o)[name].Handle(t.Context(), request)
	if err != nil || out == nil {
		t.Fatal(name, out, err)
	}
	return out
}

func TestMethodsNamesBothStepsAsConcurrent(t *testing.T) {
	methods := served(t, &owner{})
	if len(methods) != 2 || !methods["core.retirement.prepare"].Concurrent || !methods["core.retirement.ack"].Concurrent {
		t.Fatal("retirement routes", methods)
	}
}

func TestACallerThatLeftDoesNotReachTheOwner(t *testing.T) {
	o := &owner{}
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, body := range map[string]string{
		"core.retirement.prepare": `{"handoffId":"handoff-1"}`,
		"core.retirement.ack":     `{"handoffId":"handoff-1","receiptDigest":"` + exactDigest + `"}`,
	} {
		out, err := served(t, o)[name].Handle(gone, envelope.Request{
			OperationID: "operation",
			Body:        []byte(body),
		})
		if err != nil || out.Status != "unknown" || out.Code != "CHAT_HANDOFF_UNKNOWN" || out.Data != nil {
			t.Fatal(name, out, err)
		}
	}
	if o.prepared != nil || o.acknowledged != nil {
		t.Fatal("a caller that left reached the owner", o.prepared, o.acknowledged)
	}
}
