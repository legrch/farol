//go:build !darwin && !linux

// Package probe runs no Codex on this system.
package probe

import (
	"context"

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

// NewRoute is inert.
func NewRoute(string) *Client {
	return &Client{}
}

// Probe runs nothing.
func (*Client) Probe(context.Context, codex.Selected) (codex.Probed, error) {
	return codex.Probed{}, refuse(codex.ProbeFailed)
}

// Pick runs nothing.
func (*Client) Pick(context.Context, string, *codex.Expected) (codex.Probed, error) {
	return codex.Probed{}, refuse(codex.ProbeFailed)
}
