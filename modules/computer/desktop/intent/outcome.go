package intent

import (
	"errors"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/transport/desktop"
)

// Outcome classifies only explicit known refusals. Post-grant cancellation,
// late withdrawal, a poisoned root and unexpected errors remain unknown.
func Outcome(shape string, value any, err error) (*desktop.Outcome, error) {
	var refusal port.IntentRefusal
	if errors.As(err, &refusal) {
		return &desktop.Outcome{Status: "refused", Code: refusal.Error()}, nil
	}
	return desktop.ShapedResult(shape, value, err)
}

// unavailable is the refusal to look a preview up without an owner.
func unavailable() error { return errors.New("read_intent_unavailable") }
