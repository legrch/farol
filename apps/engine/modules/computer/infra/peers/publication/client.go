// Package publication asks Task what a publication of Computer carries for it.
package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// selector is Task's own derivation of what a publication carries for it.
type selector interface {
	Carry(ctx context.Context, facts *source.Facts, approval approval.Response) (any, error)
}

// Client asks Task what a publication carries for it.
type Client struct{ task selector }

var _ peer.DocumentCarrier = Client{}

// New makes a client of owner.
func New(owner selector) Client {
	return Client{task: owner}
}

// Carry gives Task the facts and Computer's projection of the approval.
func (c Client) Carry(ctx context.Context, facts *peer.DocumentFacts, decision authority.Approval) (any, error) {
	var said *source.Facts
	if facts != nil {
		said = &source.Facts{Settings: facts.Snapshot, NowMillis: facts.NowMillis, Controls: controls(facts.Controls)}
	}
	return c.task.Carry(ctx, said, approval.Project(decision))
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
