package ledger

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestCheckSettingsEdit(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*harness)
		want    ledger.Refusal
	}{
		"admits":   {func(*harness) {}, ledger.Admitted},
		"frozen":   {func(h *harness) { under(h.ledger, func() { h.ledger.state.Frozen = true }) }, ledger.Admitted},
		"reserved": {func(h *harness) { under(h.ledger, func() { h.ledger.state.Reserved = identity.ChatGPT }) }, ledger.Reserved},
	} {
		h := newHarness(t)
		test.arrange(h)
		out, err := h.ledger.checkSettingsEdit(context.Background(), checkSettingsEditQuery{})
		if err != nil || out.Refusal != test.want {
			t.Fatal(name, out, err)
		}
		if len(h.asked) != 0 {
			t.Fatal(name, "check claimed")
		}
	}
}
