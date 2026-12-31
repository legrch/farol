package audit

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Label takes the owner's workspace names where set, and only asks for the
// current ones otherwise. The index is current from here on, whether or not the
// file could be replaced, which saved tells.
func (c *Capability) Label(ctx context.Context, set bool, workspaces []audit.Label) (current []audit.Label, saved bool, err error) {
	if err := c.open(); err != nil {
		return nil, false, err
	}
	if err := ready(ctx); err != nil {
		return nil, false, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	saved = true
	if set {
		if len(workspaces) > audit.LabelCount {
			return nil, false, errUnavailable
		}
		labels := []audit.Label{}
		for _, each := range workspaces {
			label, ok := audit.NewLabel(each.WorkspaceID, each.Label)
			if !ok {
				return nil, false, errUnavailable
			}
			labels = append(labels, label)
		}
		c.labels, c.told = labels, true
		if c.Repository.SaveLabels(labels) != nil {
			saved = false
		}
	}
	return slices.Clone(c.current()), saved, nil
}
