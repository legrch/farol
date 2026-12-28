package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var answering = completing[wire.ReleaseUpdateAnswer]("ReleaseUpdateAnswer")

// Answer records what became of one taken effect. An answer for an effect not taken
// or already answered, of another kind, or of another shape changes nothing.
func (s *Server) Answer(ctx context.Context, in *releasev1.UpdateAnswer) (*releasev1.UpdateCompleted, error) {
	updater, err := s.updater.Opened()
	if err != nil {
		return nil, err
	}
	kind := rules.EffectKind(in.GetKind())
	answer, ok := decodeAnswer(kind, in.GetBody())
	if !ok {
		// It is no answer of its kind, which the updater judges after the effect.
		answer = nil
	}
	result, err := updater.Answer(ctx, owner.AnswerCommand{Effect: in.GetEffect(), Kind: kind, Answer: answer})
	if err != nil {
		return nil, err
	}
	switch result.Rejection {
	case rules.Applied:
		return &releasev1.UpdateCompleted{}, nil
	case rules.NotOutstanding:
		return nil, errNotOutstanding
	}
	return nil, errMismatched
}
