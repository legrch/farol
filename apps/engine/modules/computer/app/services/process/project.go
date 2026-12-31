package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
)

// ProjectQuery projects one command for the audit ledger.
type ProjectQuery struct{ Command string }

// ProjectResult is the filtered audit command, empty when unavailable.
type ProjectResult struct{ Command output.CommandExcerpt }

// Project filters one command for the audit ledger.
func (c *Connector) Project(ctx context.Context, query ProjectQuery) (*ProjectResult, error) {
	if !c.ready() || ctx == nil {
		return &ProjectResult{}, nil
	}
	return &ProjectResult{Command: c.filter(ctx, query.Command)}, nil
}
