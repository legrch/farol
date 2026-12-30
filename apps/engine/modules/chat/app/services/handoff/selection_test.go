package handoff

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestComposeHistorySelectsTheReaderAndStopsAtTheFirstFailure(t *testing.T) {
	for name, c := range map[string]struct {
		retiring, fresh bool
		mode            handoff.StoreMode
		steps           []string
	}{
		"no-history":      {mode: handoff.StoreCreate},
		"no-history-open": {mode: handoff.StoreOpen},
		"provisioning":    {retiring: true, mode: handoff.StoreCreate, steps: []string{"authority", "empty", "archive"}},
		"successor":       {retiring: true, mode: handoff.StoreOpen, steps: []string{"authority", "recorded", "archive"}},
		"fresh":           {fresh: true, mode: handoff.StoreOpen, steps: []string{"authority", "empty", "archive"}},
	} {
		for failed := 0; failed <= len(c.steps); failed++ {
			var steps []string
			lost := errors.New("composition failed")
			step := func(name string) func() error {
				return func() error {
					steps = append(steps, name)
					if len(steps) == failed {
						return lost
					}
					return nil
				}
			}
			err := ComposeHistory(HistorySelection{Retiring: c.retiring, Fresh: c.fresh, StoreMode: c.mode,
				Authority: step("authority"), Empty: step("empty"), Recorded: step("recorded"), Archive: step("archive")})
			want, wantErr := c.steps, error(nil)
			if failed > 0 {
				want, wantErr = c.steps[:failed], lost
			}
			if err != wantErr || !slices.Equal(steps, want) {
				t.Fatal(name, failed, steps, err)
			}
		}
	}
}
