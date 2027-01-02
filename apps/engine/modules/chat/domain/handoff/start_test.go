package handoff

import (
	"errors"
	"slices"
	"testing"
)

func TestOpenJournalSelectsOneWayForTheStart(t *testing.T) {
	lost := errors.New("opening refused")
	for name, c := range map[string]struct {
		fresh    bool
		lifetime string
		strict   int
		handoff  int
	}{
		"handoff":       {lifetime: "host-1", handoff: 1},
		"fresh":         {fresh: true, lifetime: "host-1", strict: 1},
		"fresh-unnamed": {fresh: true, strict: 1},
		"legacy":        {strict: 1},
	} {
		for _, fail := range []error{nil, lost} {
			strict, handoff := 0, 0
			err := SelectJournal(c.fresh, c.lifetime,
				func() error { strict++; return fail },
				func() error { handoff++; return fail })
			if err != fail || strict != c.strict || handoff != c.handoff {
				t.Fatal(name, fail, err, strict, handoff)
			}
		}
	}
}

func TestComposeHistorySelectsTheReaderAndStopsAtTheFirstFailure(t *testing.T) {
	for name, c := range map[string]struct {
		retiring bool
		fresh    bool
		mode     StoreMode
		steps    []string
	}{
		"no-history":      {mode: StoreCreate},
		"no-history-open": {mode: StoreOpen},
		"provisioning":    {retiring: true, mode: StoreCreate, steps: []string{"authority", "empty", "archive"}},
		"successor":       {retiring: true, mode: StoreOpen, steps: []string{"authority", "recorded", "archive"}},
		"fresh":           {fresh: true, mode: StoreOpen, steps: []string{"authority", "empty", "archive"}},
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
			err := SelectHistory(HistorySelection{
				Retiring:  c.retiring,
				Fresh:     c.fresh,
				StoreMode: c.mode,
				Authority: step("authority"),
				Empty:     step("empty"),
				Recorded:  step("recorded"),
				Archive:   step("archive"),
			})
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
