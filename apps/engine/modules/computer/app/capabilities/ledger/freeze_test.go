package ledger

import (
	"context"
	"errors"
	"testing"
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
		{"pending", map[string]*record{"a": {settled: true}, "b": {pending: true}}, errRetired},
		{"unsettled", map[string]*record{"a": {}}, errRetired},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			for id, r := range test.records {
				LedgerFixtureOf(h.ledger).Records()[id] = r
			}
			out, err := h.ledger.freeze(context.Background(), FreezeCommand{Unknown: errRetired})
			state := LedgerFixtureOf(h.ledger).State()
			if err != nil || out.Retired != test.want || !state.Frozen || state.Retired != test.want || h.gate.held.Load() {
				t.Fatal(err, out, state)
			}
			// A second freeze returns the kept judgement and never judges again.
			records := LedgerFixtureOf(h.ledger).Records()
			clear(records)
			if test.want == nil {
				records["late"] = &record{pending: true}
			}
			again, err := h.ledger.freeze(context.Background(), FreezeCommand{Unknown: errors.New("other")})
			if err != nil || again.Retired != test.want {
				t.Fatal("second freeze changed the judgement", err, again)
			}
		})
	}
}

func TestFreezeRequiresTheUnknownError(t *testing.T) {
	h := newHarness(t)
	if out, err := h.ledger.freeze(context.Background(), FreezeCommand{}); !errors.Is(err, errDependencies) || out != nil || LedgerFixtureOf(h.ledger).State().Frozen {
		t.Fatal(out, err)
	}
}
