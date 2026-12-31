// Package model asks Task whether its saved model policy serves a Codex Task.
package model

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
)

// resolver is Task's published model policy.
type resolver interface {
	Resolve(context.Context, policy.Request) (*policy.Response, error)
}

// Client resolves the saved Task model policy.
type Client struct{ owner resolver }

var _ peer.DocumentModels = Client{}

// New makes a client of owner.
func New(owner resolver) Client {
	return Client{owner: owner}
}

// Ready reports that the policy resolves a model for a Codex Task. A failure of
// the policy is not ready.
func (m Client) Ready(ctx context.Context, _ uint64, tasks any) bool {
	result, err := m.owner.Resolve(ctx, policy.Request{Config: document.Compact(tasks), Selection: []byte(`{"harness":"codex"}`)})
	return err == nil && result.Status == "ready"
}
