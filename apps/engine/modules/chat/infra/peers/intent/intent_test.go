package intent

import (
	"context"
	"errors"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

var (
	ctx     = context.Background()
	errLost = errors.New("lost")
	receipt = peerport.ReadReceipt{
		OwnerID:       "o",
		SessionID:     "s",
		TaskID:        "t",
		TaskEpoch:     "1",
		ParticipantID: "p",
		TurnID:        "u",
		Generation:    "2",
		OperationID:   "a",
		StoreRevision: "5",
	}
	picked = selection.Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: "key",
		ModelID:   "model",
		Effort:    "high",
		Mode:      "standard",
	}
	capture = selection.Capture{
		Selection: picked,
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
		},
		Resolution: selection.ModelResolution{
			RequestedAlias:    "a",
			RequestedExecutor: "e",
			RequestedEffort:   "f",
			RequestedMode:     "m",
			Resolved:          picked,
			ConfigSHA256:      "d",
			TranslationID:     "i",
		},
	}
)

// recorded is a labelled double of Computer's published contract.
type recorded struct {
	said any
	err  error
}
