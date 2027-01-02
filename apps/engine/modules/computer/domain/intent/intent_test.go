package intent

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestBindingCorrelatesOneTurnForComputer(t *testing.T) {
	binding := Binding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         2,
		ParticipantID:     "participant",
		TurnID:            "admitted",
		OperationID:       "operation",
		TurnGeneration:    3,
	}
	for name, turn := range map[string]string{
		"admitted":  "admitted",
		"follow-up": "next",
		"none":      "",
	} {
		want := authority.Binding{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "session",
				TaskID:    "task",
				TaskEpoch: 2,
			},
			ParticipantID: "participant",
			TurnID:        turn,
		}
		if got := binding.Computer(turn); got != want {
			t.Error(name, got)
		}
	}
}
