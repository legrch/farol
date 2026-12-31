package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// Selector is Task's own derivation of what a publication carries for it.
type Selector interface {
	Carry(ctx context.Context, facts *contract.Facts, approval approvalct.Response) (any, error)
}

// Carrier asks Task what a publication carries for it.
type Carrier struct{ Task Selector }

var _ peer.DocumentCarrier = Carrier{}

// Carry gives Task the facts and Computer's projection of the approval.
func (c Carrier) Carry(ctx context.Context, facts *peer.DocumentFacts, decision authority.Approval) (any, error) {
	var said *contract.Facts
	if facts != nil {
		said = &contract.Facts{Settings: facts.Snapshot, NowMillis: facts.NowMillis, Controls: controls(facts.Controls)}
	}
	return c.Task.Carry(ctx, said, approvalct.Project(decision))
}

// Measured gives Task the last measurement as last holds it, nil without one.
func Measured(last func() *settings.Controls) func() *contract.Controls {
	return func() *contract.Controls { return controls(last()) }
}

func controls(in *settings.Controls) *contract.Controls {
	if in == nil {
		return nil
	}
	return &contract.Controls{ExecutableSHA256: in.ExecutableSHA256, Message: control(in.Message), Interrupt: control(in.Interrupt), MessageLacking: in.MessageLacking}
}

func control(in *settings.Control) *contract.Control {
	if in == nil {
		return nil
	}
	out := contract.Control(*in)
	return &out
}
