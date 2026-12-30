package settings

import "context"

// RecordCommand is one change the desktop asks for by itself.
type RecordCommand struct{ Asked }

// RecordResult is its answer.
type RecordResult struct{ Outcome }

// Record makes one change of the desktop's own. A kind that is another owner's, or an input that is no change, is refused before
// anything is asked.
func (s *Service) Record(ctx context.Context, command RecordCommand) (*RecordResult, error) {
	writer, change, err := ParseChange(command.Asked, s.deps.BuildID)
	if err != nil || !command.Recordable() {
		return &RecordResult{s.refused(codeInvalid)}, nil
	}
	writer.Settings = s
	result, err := writer.Change(ctx, change)
	if err != nil {
		return nil, err
	}
	return &RecordResult{result.Outcome}, nil
}
