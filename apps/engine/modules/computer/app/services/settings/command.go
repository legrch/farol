package settings

import "context"

// RecordCommand is one change the desktop asks for by itself.
type RecordCommand struct{ Asked }

// RecordResult is its answer.
type RecordResult struct{ Outcome }

// Record makes one change of the desktop's own. A kind that is another owner's, or an input that is no change, is refused before
// anything is asked, and so is any while an update holds the authority.
func (s *Service) Record(ctx context.Context, command RecordCommand) (*RecordResult, error) {
	change, err := command.Asked.Command(s.deps.BuildID)
	if err != nil || !recordable[command.Kind] {
		return &RecordResult{s.refused(codeInvalid)}, nil
	}
	if s.deps.Work != nil {
		leave, begun := s.deps.Work()
		if !begun {
			return &RecordResult{s.refused(codeAuthority)}, nil
		}
		defer leave()
	}
	result, err := s.Change(ctx, change)
	if err != nil {
		return nil, err
	}
	return &RecordResult{result.Outcome}, nil
}

// recordable are the changes the desktop may ask for by itself: what it measured
// and what the owner prefers. Any other kind is refused, a new one too: a change
// of the authority belongs to its owner, and the records of the key, the connector
// and the edits to theirs.
var recordable = map[string]bool{
	"general": true, "visitStep": true, "journey": true, "observeChatGpt": true, "capture": true,
	"selectClient": true, "selectApp": true,
}
