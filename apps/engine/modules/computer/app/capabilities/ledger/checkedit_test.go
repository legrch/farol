package ledger

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestCheckSettingsEdit(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*harness)
		want    ledger.Refusal
	}{
		"admits":   {func(*harness) {}, ledger.Admitted},
		"frozen":   {func(h *harness) { LedgerFixtureOf(h.ledger).State().Frozen = true }, ledger.Admitted},
		"reserved": {func(h *harness) { LedgerFixtureOf(h.ledger).State().Reserved = true }, ledger.Reserved},
		"staging":  {func(h *harness) { h.staging.pending = true }, ledger.Staging},
		"scratch": {func(h *harness) {
			LedgerFixtureOf(h.ledger).Records()["scratch"] = &record{pending: true, scratch: true}
		}, ledger.Staging},
	} {
		h := newHarness(t)
		test.arrange(h)
		out, err := h.ledger.checkSettingsEdit(context.Background(), checkSettingsEditQuery{})
		if err != nil || out.Refusal != test.want {
			t.Fatal(name, out, err)
		}
		if claim.FixtureOf(h.claims).Len() != 0 {
			t.Fatal(name, "check claimed")
		}
	}
}
