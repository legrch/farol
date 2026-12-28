// Package continuity adapts Chat's context of task conversations to Task's
// Contexts port. It maps values only and keeps every error.
package continuity

import (
	"context"

	chat "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// contract is the published Chat surface this peer uses.
type contract interface {
	Recover(context.Context, chat.RecoverRequest) (*chat.RecoverResponse, error)
	Delete(context.Context, chat.DeleteRequest) (*chat.DeleteResponse, error)
}

type Peer struct{ chat contract }

var _ client.Contexts = (*Peer)(nil)

func New(owner *chat.Contract) *Peer { return &Peer{chat: owner} }

func (p *Peer) Recover(ctx context.Context, tasks []string, loaded bool) (client.ContextRecovery, error) {
	found, err := p.chat.Recover(ctx, chat.RecoverRequest{Tasks: tasks, Loaded: loaded})
	if err != nil {
		return client.ContextRecovery{}, err
	}
	out := client.ContextRecovery{Restored: found.Restored, Code: found.Code, Shown: map[string]registry.ContextSummary{}}
	for _, view := range found.Views {
		// An epoch below one is no context, and is refused where it is stored.
		out.Shown[view.TaskID] = registry.ContextSummary{Presence: registry.Reported, Epoch: uint64(max(view.Epoch, 0)),
			Phase: registry.ContextStage(view.Phase), Source: registry.Source(view.Source), Code: view.Code}
	}
	return out, nil
}

func (p *Peer) Delete(ctx context.Context, task string) error {
	_, err := p.chat.Delete(ctx, chat.DeleteRequest{TaskID: task})
	return err
}
