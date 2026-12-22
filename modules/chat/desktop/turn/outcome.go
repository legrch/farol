package turn

import (
	"errors"

	"github.com/legrch/farol/transport/desktop"
)

// refusal is an explicit known refusal. Post-grant cancellation and unexpected
// errors are never of this type and remain unknown.
type refusal string

func (e refusal) Error() string { return string(e) }

func outcome(shape string, value any, err error) (*desktop.Outcome, error) {
	var refused refusal
	if errors.As(err, &refused) {
		return &desktop.Outcome{Status: "refused", Code: refused.Error()}, nil
	}
	return desktop.ShapedResult(shape, value, err)
}
