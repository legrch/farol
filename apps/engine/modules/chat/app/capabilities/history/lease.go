package history

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

type lease struct{ owner *state }

func (l *lease) WithCurrent(ctx context.Context, inspect func(capability.HistoryReadScope) error) error {
	if l == nil || l.owner == nil || inspect == nil {
		return errAuthorityInvalid
	}
	a := l.owner
	a.gate.Lock()
	defer a.gate.Unlock()
	if err := a.current(ctx); err != nil {
		return err
	}
	if err := inspect(a.scope); err != nil {
		return err
	}
	return a.current(ctx)
}

var _ capability.HistoryReadLease = (*lease)(nil)
