package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// Selector is Task's own derivation of what a publication carries for it.
type Selector interface {
	Carry(ctx context.Context, facts *source.Facts, approval approval.Response) (any, error)
}

// Carrier asks Task what a publication carries for it.
type Carrier struct{ Task Selector }

var _ peer.DocumentCarrier = Carrier{}

// Carry gives Task the facts and Computer's projection of the approval.
func (c Carrier) Carry(ctx context.Context, facts *peer.DocumentFacts, decision authority.Approval) (any, error) {
	var said *source.Facts
	if facts != nil {
		said = &source.Facts{Settings: facts.Snapshot, NowMillis: facts.NowMillis, Controls: controls(facts.Controls)}
	}
	return c.Task.Carry(ctx, said, approval.Project(decision))
}

// Measured gives Task the last measurement as last holds it, nil without one.
func Measured(last func() *settings.Controls) func() *source.Controls {
	return func() *source.Controls { return controls(last()) }
}

func controls(in *settings.Controls) *source.Controls {
	if in == nil {
		return nil
	}
	return &source.Controls{ExecutableSHA256: in.ExecutableSHA256, Message: control(in.Message), Interrupt: control(in.Interrupt), MessageLacking: in.MessageLacking}
}

func control(in *settings.Control) *source.Control {
	if in == nil {
		return nil
	}
	out := source.Control(*in)
	return &out
}
