package settings

import (
	"context"

	"github.com/legrch/farol/gen/computer/v1"
)

// Change makes one change of the desktop's own.
func (s *Server) Change(ctx context.Context, in *computer.SettingsDocumentChange) (*computer.SettingsAnswer, error) {
	return answered(s.owner.Ask(ctx, asked(in))), nil
}
