package log

import (
	"context"
	"fmt"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Open starts the log of a connection and asks for the names of the workspaces.
func (e *Capability) Open(ctx context.Context, member clientport.Member, binding identity.Binding) (clientport.MemberLog, error) {
	id, err := e.dependencies.IDs.NewID()
	if err != nil {
		return nil, err
	}
	j := &recorder{
		deps:    e.dependencies,
		member:  member,
		binding: binding,
		ctx:     context.WithoutCancel(ctx),
		turn:    gate.New(),
		mu:      gate.New(),
		writer:  fmt.Sprintf("%013d-%s", e.dependencies.Clock.Now().UnixMilli(), id),
	}
	j.queue.saved = j.queue.counts
	j.labels = j.named(ctx)
	return j, nil
}
