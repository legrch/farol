//go:build !darwin && !linux

// Package probe runs no Codex on this system.
package probe

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Client refuses every probe.
type Client struct{}

// New is inert.
func New(string) *Client {
	return &Client{}
}

// NewCheck is inert.
func NewCheck(string) *Client {
	return &Client{}
}

// Pick runs nothing.
func (*Client) Pick(context.Context, clientport.PickParams) (codex.Probed, error) {
	return codex.Probed{}, refuse(codex.ProbeFailed)
}
