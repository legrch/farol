package settings

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Change makes one change of the desktop's own.
func (s *Server) Change(ctx context.Context, in *computerv1.SettingsDocumentChange) (*computerv1.SettingsAnswer, error) {
	return answered(s.owner.Ask(ctx, asked(in))), nil
}
