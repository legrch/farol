package operations

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// found is what one lookup answered.
type found struct {
	status string
	stage  string
	reason string
}

// Lookup is that of the log, under the path authority of one caller, which
// authorize answers; nil grants nothing. It asks nobody for authority once
// nobody waits.
func (c *Capability) Lookup(ctx context.Context, query audit.LookupQuery, authorize func(context.Context) string) (status, stage, reason string, err error) {
	result, err := reading(ctx, c.calls, func(ctx context.Context) (*found, error) {
		status, stage, reason, err := c.Log.Lookup(ctx, query, authorize)
		return &found{status, stage, reason}, err
	})
	if err != nil {
		return "", "", "", err
	}
	return result.status, result.stage, result.reason, nil
}
