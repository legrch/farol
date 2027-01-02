package audit

import (
	"context"
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Label takes the owner's workspace names where set, and only asks for the
// current ones otherwise. The index is current from here on, whether or not the
// file could be replaced, which saved tells.
func (c *Capability) Label(ctx context.Context, params capabilityport.LabelParams) (*capabilityport.LabelResult, error) {
	if err := c.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	saved := true
	if params.Set {
		if len(params.Workspaces) > audit.LabelCount {
			return nil, errUnavailable
		}
		labels := []audit.Label{}
		for _, each := range params.Workspaces {
			label, ok := audit.NewLabel(each.WorkspaceID, each.Label)
			if !ok {
				return nil, errUnavailable
			}
			labels = append(labels, label)
		}
		c.labels, c.told = labels, true
		if c.Repository.SaveLabels(labels) != nil {
			saved = false
		}
	}
	return &capabilityport.LabelResult{
		Current: slices.Clone(c.current()),
		Saved:   saved,
	}, nil
}
