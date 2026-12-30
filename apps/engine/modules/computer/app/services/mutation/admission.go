package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// check qualifies the pinned target under the original lease. The engine
// checks it again at admission, native publication and disclosure.
func (s *ConnectorService) check(ctx context.Context, edit folder.Edit) error {
	_, err := s.engine.current(ctx, edit.Workspace(), edit.Path(), nil, nil)
	return err
}
