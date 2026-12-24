package recovery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// Inventory lends WithTask and Namespaces to the recovery service as its port.
type Inventory struct{}

var _ client.RecoveryNamespaces = Inventory{}

// WithTask applies WithTask.
func (Inventory) WithTask(ctx context.Context, task recovery.RecoveryRoot, visit func() error) error {
	return WithTask(ctx, profile.Root(task), visit)
}

// Namespaces applies Namespaces.
func (Inventory) Namespaces(ctx context.Context, computer, chat, task recovery.RecoveryRoot, steps int) error {
	return Namespaces(ctx, profile.Root(computer), profile.Root(chat), profile.Root(task), steps)
}
