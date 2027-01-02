package operations

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Lookup is that of the log, under the path authority of one caller, which
// authorize answers; nil grants nothing. It asks nobody for authority once
// nobody waits.
func (c *Capability) Lookup(ctx context.Context, query audit.LookupQuery, authorize func(context.Context) string) (status, stage, reason string, err error) {
	result, err := reading(ctx, c.calls, func(ctx context.Context) (*capabilityport.LookupResult, error) {
		return c.Log.Lookup(ctx, capabilityport.LookupParams{
			Query:     query,
			Authorize: authorize,
		})
	})
	if err != nil {
		return "", "", "", err
	}
	return result.Status, result.Stage, result.Reason, nil
}
