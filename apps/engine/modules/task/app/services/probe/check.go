package probe

import (
	"context"
	"errors"
	"slices"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// CheckQuery names the executable, and what a search read there where one did.
type CheckQuery struct {
	Path     string
	Expected *codex.Expected
}

// CheckResult is what was proven, or why nothing was: Refused is nil for a check
// that was made.
type CheckResult struct {
	Probed  codex.Probed
	Refused *domain.CodexFailure
}

// Check runs the executable once for each of its two questions. A caller that
// left gets its context's error, and the running program has ended.
func (s *Service) Check(ctx context.Context, q CheckQuery) (*CheckResult, error) {
	probed, err := s.d.Probe.Pick(ctx, clientport.PickParams{
		Name:     q.Path,
		Expected: q.Expected,
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == nil {
		return &CheckResult{Probed: probed}, nil
	}
	var failed *domain.CodexFailure
	if errors.As(err, &failed) && slices.Contains([]string{codex.SelectionInvalid, codex.ExecutableUnsafe,
		codex.CandidateStale, codex.ProbeFailed, codex.Incompatible}, failed.Code) {
		return &CheckResult{Refused: failed}, nil
	}
	return nil, err
}
