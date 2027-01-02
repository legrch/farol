package intent

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func TestGivenKeepsTheRequestedAndResolvedModelsDistinct(t *testing.T) {
	chosen := selection.Selection{
		Alias:   "requested",
		ModelID: "first",
	}
	resolved := selection.Selection{
		Alias:   "resolved",
		ModelID: "second",
	}
	in := selection.Capture{
		Selection: chosen,
		Required: selection.RequiredControls{
			Mode:      true,
			Connector: true,
		},
		Resolution: selection.ModelResolution{
			RequestedAlias:    "alias",
			RequestedExecutor: "executor",
			RequestedEffort:   "effort",
			RequestedMode:     "mode",
			Resolved:          resolved,
			ConfigSHA256:      "config",
			TranslationID:     "translation",
		},
	}
	want := intentpeer.Capture{
		Selection: intentpeer.Selection(chosen),
		Required: intentpeer.Controls{
			Mode:      true,
			Connector: true,
		},
		Resolution: intentpeer.Resolution{
			RequestedAlias:    "alias",
			RequestedExecutor: "executor",
			RequestedEffort:   "effort",
			RequestedMode:     "mode",
			Resolved:          intentpeer.Selection(resolved),
			ConfigSHA256:      "config",
			TranslationID:     "translation",
		},
	}
	if got := given(in); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
