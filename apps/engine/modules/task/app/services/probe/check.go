package probe

import (
	"context"
	"errors"
	"slices"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// CheckCodexQuery names the executable, and what a search read there where one did.
type CheckCodexQuery struct {
	Path     string
	Expected *codex.Expected
}

// CheckCodexResult is what was proven, or why nothing was: Refused is nil for a check
// that was made.
type CheckCodexResult struct {
	Probed  codex.Probed
	Refused *domain.CodexFailure
}

// CheckCodex runs the executable once for each of its two questions. A caller that
// left gets its context's error, and the running program has ended.
func (s *Service) CheckCodex(ctx context.Context, q CheckCodexQuery) (*CheckCodexResult, error) {
	probed, err := s.d.Probe.Pick(ctx, clientport.PickParams{
		Name:     q.Path,
		Expected: q.Expected,
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == nil {
		return &CheckCodexResult{Probed: probed}, nil
	}
	var failed *domain.CodexFailure
	if errors.As(err, &failed) && slices.Contains([]string{codex.SelectionInvalid, codex.ExecutableUnsafe,
		codex.CandidateStale, codex.ProbeFailed, codex.Incompatible}, failed.Code) {
		return &CheckCodexResult{Refused: failed}, nil
	}
	return nil, err
}
