package settings

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

func TestTheStoppedDocumentIsOneTurnOfTheSettingsOwner(t *testing.T) {
	for name, row := range map[string]struct {
		current bool
		lose    bool
		status  connector.RecordStatus
	}{
		"written":     {current: true, status: connector.RecordDone},
		"not current": {status: connector.RecordRefused},
		"lost":        {current: true, lose: true, status: connector.RecordUnknown},
	} {
		ctx := context.Background()
		file := &memory{
			saved: ready(t),
			lose:  row.lose,
		}
		owner := New(settingsfixture.Complete(Deps{
			Documents: file,
			IDs:       freshIDs(func() string { return "00000000-0000-4000-8000-000000000001" }),
		}))
		out := owner
		if out.Current(ctx) != nil {
			t.Fatal("nothing is shown before the owner read the file")
		}
		owner.Initialize(ctx, false)
		before := out.Current(ctx)
		var intent journal.StopSettingsPlan
		stopped := out.RecordStop(ctx, capabilityport.AuthorityRecordsStopParams{
			Selection: settings.Selection{
				EffectID:            "effect",
				ExpectedRevision:    before.Count("revision"),
				ExpectedDigest:      settings.DocumentDigest(before),
				ComputerGeneration:  before.Count("computer.generation"),
				ConnectorGeneration: before.Count("connectors.secureMcp.generation"),
				ConsentDigest:       settings.ConsentDigest(before),
			},
			At:      time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC),
			Admit:   func(_ context.Context, plan journal.StopSettingsPlan) error { intent = plan; return nil },
			Current: func() bool { return row.current },
		})
		recorded, receipt := stopped.Recorded, stopped.Receipt
		if recorded.Status != row.status {
			t.Fatal(name, recorded.Status, recorded.Code)
		}
		if row.status != connector.RecordDone {
			if receipt.EffectID != "" || recorded.Code != "SETTINGS_WRITE_FAILED" {
				t.Fatal(name, receipt, recorded.Code)
			}
			continue
		}
		// The digest of the stopped document over the same one at the same time.
		const written = "64561fdeb976fde186884c0360860d4fb519cf57e000d1c8cf77a949978398d6"
		if receipt.EffectID != "effect" || receipt.DocumentDigest != intent.NextDigest ||
			receipt.DocumentDigest != written || settings.DocumentDigest(file.saved) != written {
			t.Fatal(name, receipt, intent)
		}
	}
}
