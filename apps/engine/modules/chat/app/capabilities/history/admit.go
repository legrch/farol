package history

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func (h *Capability) AdmitHistoryRead(ctx context.Context) (capabilityport.HistoryReadLease, error) {
	if h == nil || h.state == nil {
		return nil, errAuthorityUnavailable
	}
	a := h.state
	a.gate.Lock()
	defer a.gate.Unlock()
	if err := a.current(ctx); err != nil {
		return nil, err
	}
	return &lease{owner: a}, nil
}
