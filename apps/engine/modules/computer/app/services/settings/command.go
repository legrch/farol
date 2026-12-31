package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// RecordCommand is one change the desktop asks for by itself.
type RecordCommand struct{ request.Asked }

// RecordResult is its answer.
type RecordResult struct{ Outcome }

// Record makes one change of the desktop's own. A kind that is another owner's, or an input that is no change, is refused before
// anything is asked.
func (s *Service) Record(ctx context.Context, command RecordCommand) (*RecordResult, error) {
	change, err := command.Command(s.deps.BuildID)
	if err != nil || !change.Recordable() {
		return &RecordResult{s.refused(codeInvalid)}, nil
	}
	result, err := s.Change(ctx, ChangeCommand(change))
	if err != nil {
		return nil, err
	}
	return &RecordResult{result.Outcome}, nil
}
