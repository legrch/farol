package audit

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestARefusedProofIsOneRowOfCodex(t *testing.T) {
	shared, store, clock := logged()
	rows := NewCodex(shared.log, clock.Now)
	for _, row := range []struct{ proof, code, outcome string }{
		{"base", "CODEX_HOST_COMPACTION_UNAVAILABLE", "refused"},
		{"handoff", "CODEX_HOST_TASK_SOURCE_UNCONFIRMED", "unknown"},
		{"followup", "CODEX_HOST_FOLLOWUP_UNAVAILABLE", "refused"},
		{"message", "CODEX_HOST_MESSAGE_UNAVAILABLE", "refused"},
		{"interrupt", "CODEX_HOST_INTERRUPT_UNAVAILABLE", "refused"},
	} {
		store.entries = nil
		rows.Refused(context.Background(), settings.SchemaRefusal{Proof: row.proof, Code: row.code}, 1500*time.Millisecond)
		if len(store.entries) != 1 {
			t.Fatal(row.proof, len(store.entries))
		}
		got := store.entries[0]
		// A code or a kind that the inventory lacks would be written as another one.
		if got.Source != "Codex" || got.Kind != "host.codex-"+row.proof+"-schema" || got.Outcome != row.outcome || got.Code == nil || *got.Code != row.code ||
			got.DurationMs == nil || *got.DurationMs != 1500 || got.At != clock.now.UnixMilli() || got.Lifecycle != nil {
			t.Errorf("%s: %+v", row.proof, got)
		}
	}
}

// A row that cannot be written is left out, and the check is told nothing.
func TestAFullDiskIsNotTheChecksAffair(t *testing.T) {
	shared, store, clock := logged()
	store.full = true
	NewCodex(shared.log, clock.Now).Refused(context.Background(), settings.SchemaRefusal{Proof: "message", Code: "CODEX_HOST_MESSAGE_UNAVAILABLE"}, 0)
	if len(store.entries) != 0 {
		t.Fatal(store.entries)
	}
}
