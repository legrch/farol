package operation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestSettleSettingsEditSettlesOnlyTheObservedEditUnderTheGate(t *testing.T) {
	want := ledger.Edit{Workspace: "work", Path: "note.md", Generation: 3}
	other := ledger.Edit{Workspace: "work", Path: "other.md", Generation: 3}
	scratch := ledger.Edit{Workspace: "work", Path: ".farol-self-test-op", Generation: 3}
	for _, test := range []struct {
		name    string
		record  *edited
		edit    ledger.Edit
		settled bool
	}{
		{"absent", nil, want, false},
		{"connector scoped", &edited{record: &record{}}, want, false},
		{"another edit", &edited{record: &record{}, edit: &other}, want, false},
		{"another generation", &edited{record: &record{}, edit: &want}, ledger.Edit{Workspace: "work", Path: "note.md", Generation: 4}, false},
		{"pending", &edited{record: &record{pending: true}, edit: &want}, want, false},
		{"self-test scratch", &edited{record: &record{scratch: true}, edit: &scratch}, scratch, false},
		{"observed edit", &edited{record: &record{}, edit: &want}, want, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, l := newEditedLedger(t)
			if test.record != nil {
				LedgerFixtureOf(l).Records()["op"] = test.record
			}
			out, err := l.SettleSettingsEdit(context.Background(), SettleSettingsEditCommand[*edited]{OperationID: "op", Edit: test.edit, Settle: func(r *edited) {
				if !h.gate.held.Load() || r != test.record {
					t.Error("settled without the gate or another record")
				}
				r.settled = true
			}})
			if err != nil || out.Settled != test.settled || h.gate.held.Load() {
				t.Fatal(err, out)
			}
			if test.record != nil && test.record.settled != test.settled {
				t.Fatal("record settlement", test.record.settled)
			}
		})
	}
}
