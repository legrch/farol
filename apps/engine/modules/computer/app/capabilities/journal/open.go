package journal

import (
	"context"
	"fmt"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Open starts the log of a connection and asks for the names of the workspaces.
func (e *Capability) Open(ctx context.Context, member client.Member, binding wire.Binding) (client.MemberJournal, error) {
	id, err := e.dependencies.IDs.NewID()
	if err != nil {
		return nil, err
	}
	j := &journal{deps: e.dependencies, member: member, binding: binding, ctx: context.WithoutCancel(ctx), turn: newLock(), mu: newLock(),
		writer: fmt.Sprintf("%013d-%s", e.dependencies.Clock.Now().UnixMilli(), id)}
	j.queue.saved = j.queue.counts
	j.labels = j.named(ctx)
	return j, nil
}
