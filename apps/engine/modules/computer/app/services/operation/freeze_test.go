package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

var errRetired = errors.New("retired")

func TestFreezeJudgesTheLedgerOnceUnderTheGate(t *testing.T) {
	for _, test := range []struct {
		name        string
		records     map[string]*record
		busy        bool
		unconfirmed bool
		want        error
	}{
		{"empty", nil, false, false, nil},
		{"settled", map[string]*record{"a": {settled: true}}, false, false, nil},
		{"pending", map[string]*record{"a": {settled: true}, "b": {pending: true}}, false, false, errRetired},
		{"unsettled", map[string]*record{"a": {}}, false, false, errRetired},
		{"self-test busy", map[string]*record{"a": {settled: true}}, true, false, errRetired},
		{"parent unconfirmed", nil, false, true, errRetired},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			for id, r := range test.records {
				LedgerFixtureOf(h.ledger).Records()[id] = r
			}
			h.staging.busy, h.staging.abandon = test.busy, "a"
			out, err := h.ledger.Freeze(context.Background(), FreezeCommand{Unconfirmed: test.unconfirmed, Unknown: errRetired})
			state := LedgerFixtureOf(h.ledger).State()
			if err != nil || out.Retired != test.want || !state.Frozen || state.Retired != test.want || h.staging.retired != 1 || h.gate.held.Load() {
				t.Fatal(err, out, state, h.staging.retired)
			}
			if wantMissing := test.records["a"] == nil; h.staging.read.Missing != wantMissing {
				t.Fatal("retire read the wrong record", h.staging.read)
			}
			// A second freeze returns the kept judgement and never retires again.
			h.staging.busy = !test.busy
			again, err := h.ledger.Freeze(context.Background(), FreezeCommand{Unconfirmed: !test.unconfirmed, Unknown: errors.New("other")})
			if err != nil || again.Retired != test.want || h.staging.retired != 1 {
				t.Fatal("second freeze changed the judgement", err, again, h.staging.retired)
			}
		})
	}
}

func TestFreezeRequiresTheUnknownError(t *testing.T) {
	h := newHarness(t)
	if out, err := h.ledger.Freeze(context.Background(), FreezeCommand{}); !errors.Is(err, ErrDependencies) || out != nil || LedgerFixtureOf(h.ledger).State().Frozen {
		t.Fatal(out, err)
	}
}

// Freeze reads the staging state only with its own Gate held.
func TestFreezeRetiresStagingUnderTheGate(t *testing.T) {
	h := newHarness(t)
	h.staging.abandon = "absent"
	if _, err := h.ledger.Freeze(context.Background(), FreezeCommand{Unknown: errRetired}); err != nil || !h.staging.read.Missing {
		t.Fatal(err, h.staging.read)
	}
	if got := ledger.PhaseOf(false, true); got != ledger.Settled {
		t.Fatal(got)
	}
}
