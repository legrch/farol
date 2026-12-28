package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// close is the desktop's Close: it stops new work and waits for what was issued,
// which the desktop still performs and answers. Every caller joins the one
// close.
func (a *Adapter) close() envelope.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*envelope.Outcome, error) {
		_, err := s.Close(ctx, owner.CloseCommand{})
		return completed(err)
	})
}
