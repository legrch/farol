package history

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

type lease struct {
	owner *state
}

func (l *lease) WithCurrent(ctx context.Context, inspect func(capabilityport.HistoryReadScope) error) error {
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

var _ capabilityport.HistoryReadLease = (*lease)(nil)
