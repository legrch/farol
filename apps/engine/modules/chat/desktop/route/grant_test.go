package route

import (
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestGrantAndReportUseClosedWords(t *testing.T) {
	h := newHarness(t)
	got, epoch := h.started("t", "a")
	ask := fmt.Sprintf(`{"turn":%q,"epoch":%q}`, got.Turn, epoch)
	grant := decode[wire.ChatRouteGranted](h, "grant", ask)
	if grant.Permit != "granted" || grant.Grant == "0" {
		t.Fatal(grant)
	}
	h.expect("grant", ask, `{"permit":"spent","grant":"0"}`)
	h.expect("grant", fmt.Sprintf(`{"turn":%q,"epoch":"9"}`, got.Turn), `{"permit":"stale","grant":"0"}`)
	h.expect("report", fmt.Sprintf(`{"turn":%q,"epoch":%q,"grant":"999","activation":"pressed"}`, got.Turn, epoch), `{"accepted":false}`)
	h.expect("report", fmt.Sprintf(`{"turn":%q,"epoch":%q,"grant":%q,"activation":"withheld"}`, got.Turn, epoch, grant.Grant), `{"accepted":true}`)
	h.expect("drain", `{}`, `{"owing":false}`)
	h.expect("grant", ask, `{"permit":"drained","grant":"0"}`)
	h.expect("grant", `{"turn":"99","epoch":"1"}`, `{"permit":"drained","grant":"0"}`)
}

// Every permit and every activation of the domain has its wire word.
func TestEveryPermitAndActivationHasAWord(t *testing.T) {
	for permit := turn.Granted; permit <= turn.DeniedSpent; permit++ {
		if permits[permit] == "" {
			t.Fatal(permit)
		}
	}
	if len(activations) != int(turn.SendUnreadable) {
		t.Fatal(activations)
	}
}
