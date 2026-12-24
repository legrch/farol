package authority

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// memory is the settings file in memory. lose makes a written replacement
// unknown.
type memory struct {
	saved *document.Object
	lose  bool
}

func (m *memory) Load() (*document.Object, error) { return m.saved, nil }

func (m *memory) Save(next *document.Object, _ repo.DocumentFence) (bool, error) {
	m.saved = next
	return true, nil
}

func (m *memory) SaveConditional(_, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	for _, ask := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if ask != nil && ask() != nil {
			return repo.DocumentWrite{Publication: repo.DocumentNotWritten}
		}
	}
	m.saved = next
	if m.lose {
		return repo.DocumentWrite{Publication: repo.DocumentUnknown}
	}
	return repo.DocumentWrite{Publication: repo.DocumentCommitted, Document: next}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// ready is the saved document of a running connector, as the recorded rows
// hold it.
func ready(t *testing.T) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/authority-change-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []struct{ Name, Text string } }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Cases {
		if c.Name != "document:ready" {
			continue
		}
		value, err := document.Decode([]byte(c.Text))
		if err != nil {
			t.Fatal(err)
		}
		object, _ := value.(*document.Object)
		parsed, err := document.Parse(object)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	t.Fatal("no document")
	return nil
}

func TestTheStoppedDocumentIsOneTurnOfTheSettingsOwner(t *testing.T) {
	for name, row := range map[string]struct {
		current bool
		lose    bool
		status  capability.RecordStatus
	}{
		"written":     {current: true, status: capability.RecordDone},
		"not current": {status: capability.RecordRefused},
		"lost":        {current: true, lose: true, status: capability.RecordUnknown},
	} {
		ctx := context.Background()
		file := &memory{saved: ready(t), lose: row.lose}
		owner := app.New(app.Dependencies{Documents: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
		out := Records{Settings: owner}
		if out.Current(ctx) != nil {
			t.Fatal("nothing is shown before the owner read the file")
		}
		if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
			t.Fatal(err)
		}
		before := out.Current(ctx)
		var intent journal.StopSettingsPlan
		recorded, receipt := out.Stop(ctx, capability.StoppedPublication{
			Selection: settings.Selection{EffectID: "effect", ExpectedRevision: before.Count("revision"),
				ExpectedDigest:      settings.DocumentDigest(before),
				ComputerGeneration:  before.Count("computer.generation"),
				ConnectorGeneration: before.Count("connectors.secureMcp.generation"),
				ConsentDigest:       settings.ConsentDigest(before)},
			At:      time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC),
			Admit:   func(_ context.Context, plan journal.StopSettingsPlan) error { intent = plan; return nil },
			Current: func() bool { return row.current },
		})
		if recorded.Status != row.status {
			t.Fatal(name, recorded.Status, recorded.Code)
		}
		if row.status != capability.RecordDone {
			if receipt.EffectID != "" || recorded.Code != "SETTINGS_WRITE_FAILED" {
				t.Fatal(name, receipt, recorded.Code)
			}
			continue
		}
		// The stopped document the desktop wrote over the same one at the same
		// time, as the recorded rows hold its digest.
		const written = "042da07092553cd76d8a39c04a40ffe2ca6c9f62380f18546fcf92516ff444c3"
		if receipt.EffectID != "effect" || receipt.DocumentDigest != intent.NextDigest ||
			receipt.DocumentDigest != written || settings.DocumentDigest(file.saved) != written {
			t.Fatal(name, receipt, intent)
		}
	}
}
