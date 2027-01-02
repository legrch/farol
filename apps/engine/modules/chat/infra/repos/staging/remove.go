package staging

import (
	"context"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RemoveFiles deletes the copies of one operation. A root that was never made holds
// none.
func (r *Repo) RemoveFiles(_ context.Context, id string) error {
	if !operation.Identifier(id) {
		return domain.ErrAttachmentStaging
	}
	if there, err := r.present(); err != nil || !there {
		return err
	}
	if os.RemoveAll(filepath.Join(r.root, id)) != nil {
		return domain.ErrAttachmentStaging
	}
	return nil
}
