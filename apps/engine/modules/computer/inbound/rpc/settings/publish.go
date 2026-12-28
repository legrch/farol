package settings

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Publish serves the approval anew. With the measurement of a check the desktop made
// by itself it only takes that.
func (s *Server) Publish(ctx context.Context, in *computerv1.SettingsDocumentPublish) (*computerv1.SettingsAnswer, error) {
	command := service.PublishCommand{Withheld: in.GetWithheld()}
	for _, open := range in.GetUnanswered() {
		command.Unanswered = append(command.Unanswered, asked(open))
	}
	if in.Measured != nil {
		// An empty one is a measurement too, and none that can be read.
		command.Measured = []byte(in.GetMeasured())
	}
	result, err := s.owner.Publish(ctx, command)
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
