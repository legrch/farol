package workflow

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

// Store is the concrete Task filesystem as a captured workflow holds it. Two
// values are equal only for the same filesystem object, never by path or ID.
type Store struct{ files *taskrepo.Filesystem }

// Held reports the filesystem behind a profile journal. Any other journal cannot
// take part in global admission.
func Held(journal *taskrepo.Profile) (repo.WorkflowStore, bool) {
	files, ok := journal.Journal.(*taskrepo.Filesystem)
	if !ok || files == nil {
		return nil, false
	}
	return Store{files}, true
}

func (s Store) Plan(ctx context.Context, workflowID string) (wf.Plan, error) {
	plan, err := s.files.ReadWorkflow(ctx, workflowID)
	if err != nil {
		return wf.Plan{}, err
	}
	return plan.Plan, nil
}

func (s Store) Lookup(ctx context.Context, operationID string) (*repo.Operation, error) {
	return s.files.Lookup(ctx, operationID)
}
