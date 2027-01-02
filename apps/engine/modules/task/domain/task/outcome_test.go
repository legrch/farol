package task

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestOutcomeIsWhatTheJournalSays(t *testing.T) {
	way, lost := errors.New("way"), errors.New("lookup")
	known := Receipt{
		State: Known,
		Code:  "DONE",
	}
	wrapped := fmt.Errorf("way: %w", domain.ErrUnknown)
	for name, c := range map[string]struct {
		err       error
		operation *Journaled
		lookup    error
		abandoned bool
		receipt   Receipt
		kept      Kept
		want      error
	}{
		"lookup failed": {way, &Journaled{
			Receipt: known,
			Settled: true,
		}, lost, false, Receipt{}, Unsettled, domain.ErrUnknown},
		"answered, none journaled": {nil, nil, nil, false, Receipt{}, Unsettled, domain.ErrUnknown},
		"refused on the way":       {way, nil, nil, false, Receipt{}, Nothing, way},
		"unknown on the way":       {wrapped, nil, nil, false, Receipt{}, Nothing, domain.ErrUnavailable},
		"abandoned on the way":     {way, nil, nil, true, Receipt{}, Nothing, domain.ErrUnavailable},
		"unsettled":                {way, &Journaled{Receipt: known}, nil, false, Receipt{State: Uncertain}, Unsettled, nil},
		"settled after an error": {way, &Journaled{
			Receipt: known,
			Settled: true,
		}, nil, true, known, Settled, nil},
		"settled without an error": {nil, &Journaled{
			Receipt: known,
			Settled: true,
		}, nil, false, known, Settled, nil},
	} {
		receipt, kept, err := Outcome(c.err, c.operation, c.lookup, c.abandoned)
		if receipt != c.receipt || kept != c.kept || err != c.want {
			t.Error(name, receipt, kept, err)
		}
	}
}
