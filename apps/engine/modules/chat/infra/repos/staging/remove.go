package staging

import (
	"context"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Remove deletes the copies of one operation. A root that was never made holds
// none.
func (r *Repo) Remove(_ context.Context, id string) error {
	if !operation.Identifier(id) {
		return task.ErrStaging
	}
	if there, err := r.present(); err != nil || !there {
		return err
	}
	if os.RemoveAll(filepath.Join(r.root, id)) != nil {
		return task.ErrStaging
	}
	return nil
}
