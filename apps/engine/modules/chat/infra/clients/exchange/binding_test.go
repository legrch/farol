package exchange

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func pinnedLease() turn.Reservation {
	return turn.Reservation{
		Identity: turn.Identity{
			ProfileID:   "profile",
			OwnerID:     "owner",
			SessionID:   "session",
			TaskID:      "task",
			TurnID:      "turn",
			OperationID: "operation",
			Generation:  11,
		},
		BackendGeneration: "backend",
		Ordinal:           3,
		Generation:        12,
	}
}

func pinnedBinding() turn.Binding {
	return turn.Binding{
		Reservation: pinnedLease(),
		Document: turn.Document{
			ProviderState:      "bound",
			ViewID:             "view",
			ViewGeneration:     13,
			DocumentGeneration: 14,
			ConversationID:     "conversation",
		},
	}
}

func TestBindingMappingKeepsEveryField(t *testing.T) {
	raw, err := json.Marshal(toBinding(pinnedBinding()))
	if err != nil || string(raw) != pinnedBindingJSON {
		t.Fatalf("%v\n%s", err, raw)
	}
	if got := fromBinding(toBinding(pinnedBinding())); got != pinnedBinding() {
		t.Fatalf("%#v", got)
	}
}

func TestANumberIsTheDecimalItSpells(t *testing.T) {
	for value, want := range map[string]uint64{
		"0":                    0,
		"18446744073709551615": 18446744073709551615,
		"":                     0,
		"x":                    0,
	} {
		if got := number(value); got != want {
			t.Fatalf("number(%q) = %d, want %d", value, got, want)
		}
	}
}

const pinnedLeaseJSON = `{"identity":{"profileId":"profile","ownerId":"owner","sessionId":"session","taskId":"task","turnId":"turn","operationId":"operation","turnGeneration":"11"},"backendGeneration":"backend","slotOrdinal":3,"slotGeneration":"12"}`
const pinnedBindingJSON = `{"lease":` + pinnedLeaseJSON + `,"viewId":"view","viewGeneration":"13","documentGeneration":"14","conversationId":"conversation","providerState":"bound"}`
