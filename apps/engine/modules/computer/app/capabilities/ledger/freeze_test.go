package ledger

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

var errRetired = errors.New("retired")

func TestFreezeJudgesTheLedgerOnceUnderTheGate(t *testing.T) {
	for _, test := range []struct {
		name    string
		records map[string]*record
		want    error
	}{
		{"empty", nil, nil},
		{"settled", map[string]*record{"a": {settled: true}}, nil},
		{"pending", map[string]*record{
			"a": {settled: true},
			"b": {pending: true},
		}, errRetired},
		{"unsettled", map[string]*record{"a": {}}, errRetired},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			under(h.ledger, func() {
				for id, r := range test.records {
					h.ledger.records[id] = r
				}
			})
			out, err := h.ledger.freeze(context.Background(), FreezeCommand{Unknown: errRetired})
			var state ledger.State
			under(h.ledger, func() { state = h.ledger.state })
			if err != nil || out.Retired != test.want || !state.Frozen || state.Retired != test.want || h.gate.held.Load() {
				t.Fatal(err, out, state)
			}
			// A second freeze returns the kept judgement and never judges again.
			under(h.ledger, func() {
				clear(h.ledger.records)
				if test.want == nil {
					h.ledger.records["late"] = &record{pending: true}
				}
			})
			again, err := h.ledger.freeze(context.Background(), FreezeCommand{Unknown: errors.New("other")})
			if err != nil || again.Retired != test.want {
				t.Fatal("second freeze changed the judgement", err, again)
			}
		})
	}
}

func TestFreezeRequiresTheUnknownError(t *testing.T) {
	h := newHarness(t)
	out, err := h.ledger.freeze(context.Background(), FreezeCommand{})
	var frozen bool
	under(h.ledger, func() { frozen = h.ledger.state.Frozen })
	if !errors.Is(err, errDependencies) || out != nil || frozen {
		t.Fatal(out, err)
	}
}
