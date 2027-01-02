package ledger

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Dismiss gives up the delivery of an unsettled operation of the journal,
// so that no later start takes its conversation up again. It is the owner's act,
// not the restart's, so it is made also on a journal that a fresh start keeps
// closed. It takes no lease and writes nothing when nothing is unsettled.
func (c *Capability) Dismiss(ctx context.Context) (*capabilityport.DismissResult, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	record, wrote, err := c.step(ctx, change{rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
		next, write := operation.Dismiss(held, found, at)
		return next, write, nil
	}})
	// A record that was only read is not yet one that survives a crash.
	if err == nil && !wrote && record.ID != "" && c.parts.Records.PersistOperation(context.WithoutCancel(ctx)) != nil {
		err = errUnconfirmed
	}
	if err != nil {
		return nil, err
	}
	var dismissed string
	if wrote {
		dismissed = record.ID
	}
	return &capabilityport.DismissResult{
		Record:    record,
		Dismissed: dismissed,
	}, nil
}
