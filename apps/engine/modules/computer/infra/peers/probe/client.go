// Package probe has Task check the chosen Codex, in process and over its published
// contract.
package probe

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	probepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

// Checker is Task's published check.
type Checker interface {
	Check(context.Context, probepeer.Request) (*probepeer.Response, error)
}

// Client checks one Codex file.
type Client struct {
	Task Checker
}

var _ peerport.CodexProbe = Client{}
