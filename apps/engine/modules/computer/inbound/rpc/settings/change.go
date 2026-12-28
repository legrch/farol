package settings

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Change makes one change of the desktop's own.
func (s *Server) Change(ctx context.Context, in *computerv1.SettingsDocumentChange) (*computerv1.SettingsAnswer, error) {
	result, err := s.owner.Record(ctx, service.RecordCommand{Asked: asked(in)})
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
