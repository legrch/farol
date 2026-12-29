package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type ReconcileCommand struct{ Unresolved []domain.Operation }

type ReconcileResult struct{}

// Reconcile brings the fence in line with what the context store still holds as
// possibly running. Missing records are raised before anything stale goes, so a
// raise that fails never leaves fewer records than were there.
func (s *Service) Reconcile(ctx context.Context, cmd ReconcileCommand) (*ReconcileResult, error) {
	keep := map[string]domain.Operation{}
	var order []string
	for _, operation := range cmd.Unresolved {
		name := domain.Name(operation.ID)
		if _, ok := keep[name]; !ok {
			order = append(order, name)
		}
		keep[name] = operation
	}
	names, _, err := s.files.Entries()
	if err != nil {
		return nil, domain.Refused(err)
	}
	present := map[string]bool{}
	for _, name := range names {
		present[name] = true
	}
	raised := false
	for _, name := range order {
		if present[name] {
			if record, entry := s.files.Inspect(name); entry == domain.Raised && record.Operation == keep[name] {
				continue
			}
		}
		if err := s.raise(ctx, keep[name]); err != nil {
			return nil, changed(err, raised)
		}
		raised = true
	}
	var stale []string
	for _, name := range names {
		if domain.Stale(name, keep) {
			stale = append(stale, name)
		}
	}
	if err := s.remove(stale); err != nil {
		return nil, changed(err, raised)
	}
	return &ReconcileResult{}, nil
}
