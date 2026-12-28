package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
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

// Rest: an edit stays in memory.
func (e *edited) Rest() (*edited, bool) { return nil, false }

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

func TestSettingsEditOperationsRequireTheirCallback(t *testing.T) {
	_, l := newEditedLedger(t)
	if out, err := l.ReadSettingsEdit(context.Background(), ReadSettingsEditQuery[*edited]{OperationID: "op"}); !errors.Is(err, ErrDependencies) || out != nil {
		t.Fatal(out, err)
	}
	if out, err := l.SettleSettingsEdit(context.Background(), SettleSettingsEditCommand[*edited]{OperationID: "op", Edit: ledger.Edit{Workspace: "work"}}); !errors.Is(err, ErrDependencies) || out != nil {
		t.Fatal(out, err)
	}
}
