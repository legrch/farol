package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type SummarizeCommand struct{ Thread string }

type SummarizeResult struct{ Summary turn.SummaryID }

// Summarize takes a thread for a context summary. A summary and a turn of one
// thread never overlap.
func (s *Service) Summarize(_ context.Context, cmd SummarizeCommand) (*SummarizeResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	next, summary, code := s.route.Summarize(cmd.Thread)
	s.route = next
	if code != "" {
		return nil, code
	}
	return &SummarizeResult{summary}, nil
}

type SummarizedCommand struct {
	Thread  string
	Summary turn.SummaryID
}

type SummarizedResult struct{}

// Summarized releases the thread after the summary named.
func (s *Service) Summarized(_ context.Context, cmd SummarizedCommand) (*SummarizedResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.route = s.route.Summarized(cmd.Thread, cmd.Summary)
	return &SummarizedResult{}, nil
}
