package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/ledger"
)

// edited is a Settings edit record double that reports its edit identity.
type edited struct {
	*record
	edit *ledger.Edit
}

func (e *edited) Entry() ledger.Entry {
	entry := e.record.Entry()
	entry.Edit = e.edit
	return entry
}

func newEditedLedger(t *testing.T) (*harness, *Ledger[*edited]) {
	t.Helper()
	h := newHarness(t)
	l, err := NewLedger[*edited](LedgerDependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()})
	if err != nil {
		t.Fatal(err)
	}
	return h, l
}

func TestReadSettingsEditReadsOnlyTheReadableEditUnderTheGate(t *testing.T) {
	want := ledger.Edit{Workspace: "work", Path: "note.md", Generation: 3}
	other := ledger.Edit{Workspace: "work", Path: "other.md", Generation: 3}
	for _, test := range []struct {
		name   string
		record *edited
		found  bool
		read   ledger.SettingsRead
		reads  int
	}{
		{"absent", nil, false, 0, 0},
		{"connector scoped", &edited{record: &record{settled: true}}, true, ledger.SettingsCrossed, 0},
		{"another edit", &edited{record: &record{settled: true}, edit: &other}, true, ledger.SettingsCrossed, 0},
		{"pending", &edited{record: &record{pending: true}, edit: &want}, true, ledger.SettingsPending, 0},
		{"settled", &edited{record: &record{settled: true}, edit: &want}, true, ledger.SettingsReadable, 1},
		{"unsettled", &edited{record: &record{}, edit: &want}, true, ledger.SettingsReadable, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, l := newEditedLedger(t)
			if test.record != nil {
				LedgerFixtureOf(l).Records()["op"] = test.record
			}
			reads := 0
			out, err := l.ReadSettingsEdit(context.Background(), ReadSettingsEditQuery[*edited]{OperationID: "op", Edit: want, Read: func(r *edited) {
				if !h.gate.held.Load() || r != test.record {
					t.Error("read without the gate or of another record")
				}
				reads++
			}})
			if err != nil || out.Found != test.found || out.Read != test.read || reads != test.reads || h.gate.held.Load() {
				t.Fatal(err, out, reads)
			}
		})
	}
}

func TestSettleSettingsEditSettlesTheRecordUnderTheGate(t *testing.T) {
	h, l := newEditedLedger(t)
	r := &edited{record: &record{}}
	LedgerFixtureOf(l).Records()["op"] = r
	settle := func(r *edited) {
		if !h.gate.held.Load() {
			t.Error("settled without the gate")
		}
		r.settled = true
	}
	out, err := l.SettleSettingsEdit(context.Background(), SettleSettingsEditCommand[*edited]{OperationID: "op", Settle: settle})
	if err != nil || !out.Settled || !r.settled {
		t.Fatal(err, out)
	}
	out, err = l.SettleSettingsEdit(context.Background(), SettleSettingsEditCommand[*edited]{OperationID: "absent", Settle: settle})
	if err != nil || out.Settled {
		t.Fatal("an absent record was settled", err, out)
	}
}

func TestSettingsEditOperationsRequireTheirCallback(t *testing.T) {
	_, l := newEditedLedger(t)
	if out, err := l.ReadSettingsEdit(context.Background(), ReadSettingsEditQuery[*edited]{OperationID: "op"}); !errors.Is(err, ErrDependencies) || out != nil {
		t.Fatal(out, err)
	}
	if out, err := l.SettleSettingsEdit(context.Background(), SettleSettingsEditCommand[*edited]{OperationID: "op"}); !errors.Is(err, ErrDependencies) || out != nil {
		t.Fatal(out, err)
	}
}
