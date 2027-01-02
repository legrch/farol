package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Reconcile brings the fence in line with what the context store still holds as
// possibly running. Missing records are raised before anything stale goes, so a
// raise that fails never leaves fewer records than were there.
func (s *Capability) Reconcile(ctx context.Context, unresolved []fence.Operation) error {
	keep := map[string]fence.Operation{}
	var order []string
	for _, operation := range unresolved {
		name := fence.Name(operation.ID)
		if _, ok := keep[name]; !ok {
			order = append(order, name)
		}
		keep[name] = operation
	}
	entries, err := s.files.ListEntries()
	if err != nil {
		return fence.Refused(err)
	}
	present := map[string]bool{}
	for _, name := range entries.Names {
		present[name] = true
	}
	raised := false
	for _, name := range order {
		if present[name] {
			if inspection := s.files.InspectEntry(name); inspection.Entry == fence.Raised && inspection.Record.Operation == keep[name] {
				continue
			}
		}
		if err := s.Raise(ctx, keep[name]); err != nil {
			return changed(err, raised)
		}
		raised = true
	}
	var stale []string
	for _, name := range entries.Names {
		if fence.Stale(name, keep) {
			stale = append(stale, name)
		}
	}
	if err := s.remove(stale); err != nil {
		return changed(err, raised)
	}
	return nil
}
