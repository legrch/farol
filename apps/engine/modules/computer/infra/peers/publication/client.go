// Package publication asks Task what a publication of Computer carries for it.
package publication

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// selector is Task's own derivation of what a publication carries for it.
type selector interface {
	Carry(ctx context.Context, facts *sourcepeer.Facts, approval approvalpeer.Response) (any, error)
}

// Client asks Task what a publication carries for it.
type Client struct {
	task selector
}

var _ peerport.DocumentCarrier = Client{}

// New makes a client of owner.
func New(owner selector) Client {
	return Client{task: owner}
}

// Carry gives Task the facts and Computer's projection of the approval.
func (c Client) Carry(ctx context.Context, facts *peerport.DocumentFacts, decision authority.Approval) (any, error) {
	var said *sourcepeer.Facts
	if facts != nil {
		said = &sourcepeer.Facts{
			Settings:  facts.Snapshot,
			NowMillis: facts.NowMillis,
			Controls:  controls(facts.Controls),
		}
	}
	return c.task.Carry(ctx, said, approvalpeer.Project(decision))
}

// Measured gives Task the last measurement as last holds it, nil without one.
func Measured(last func() *settings.Controls) func() *sourcepeer.Controls {
	return func() *sourcepeer.Controls { return controls(last()) }
}

func controls(in *settings.Controls) *sourcepeer.Controls {
	if in == nil {
		return nil
	}
	return &sourcepeer.Controls{
		ExecutableSHA256: in.ExecutableSHA256,
		Message:          control(in.Message),
		Interrupt:        control(in.Interrupt),
		MessageLacking:   in.MessageLacking,
	}
}

func control(in *settings.Control) *sourcepeer.Control {
	if in == nil {
		return nil
	}
	out := sourcepeer.Control(*in)
	return &out
}
