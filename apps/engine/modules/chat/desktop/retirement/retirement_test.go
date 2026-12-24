package retirement

import (
	"context"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/transport/desktop"
)

// owner answers both steps and records what reached it.
type owner struct {
	prepared     []app.PrepareCommand
	acknowledged []app.RetirementAcknowledgeCommand
	err          error
}

func (o *owner) Prepare(_ context.Context, cmd app.PrepareCommand) (*app.PrepareResult, error) {
	o.prepared = append(o.prepared, cmd)
	if o.err != nil {
		return nil, o.err
	}
	out := &app.PrepareResult{}
	out.Publication.HandoffID, out.Publication.ReceiptDigest = cmd.HandoffID, [32]byte{1}
	return out, nil
}

func (o *owner) Acknowledge(_ context.Context, cmd app.RetirementAcknowledgeCommand) (*app.RetirementAcknowledgeResult, error) {
	o.acknowledged = append(o.acknowledged, cmd)
	if o.err != nil {
		return nil, o.err
	}
	return &app.RetirementAcknowledgeResult{Digest: [32]byte{2}}, nil
}

var exactDigest = "01" + strings.Repeat("0", 62)

func call(t *testing.T, o *owner, name string, request desktop.Request) *desktop.Outcome {
	t.Helper()
	out, err := Methods(o)[name].Handle(context.Background(), request)
	if err != nil || out == nil {
		t.Fatal(name, out, err)
	}
	return out
}

func TestMethodsNamesBothStepsAsConcurrent(t *testing.T) {
	methods := Methods(&owner{})
	if len(methods) != 2 || !methods["core.retirement.prepare"].Concurrent || !methods["core.retirement.ack"].Concurrent {
		t.Fatal("retirement routes", methods)
	}
}
