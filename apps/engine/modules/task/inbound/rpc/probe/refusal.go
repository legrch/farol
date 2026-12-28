package probe

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// refusal answers every unclassified failure alike: nothing was found out. A
// caller that left is not answered: the desktop reads that as unknown.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, context.Canceled) {
		return nil, err
	}
	return &envelope.Outcome{Status: "unavailable", Code: codex.ProbeFailed}, nil
}

// ended answers a call that ended before anything ran.
func ended(*wire.TaskCodexProbe) error { return context.Canceled }
