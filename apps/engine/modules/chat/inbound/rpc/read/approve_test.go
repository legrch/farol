package read

import (
	"strings"
	"testing"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var key = strings.Repeat("b", 64)

func confirmation() wire.ChatReadonlyApprove {
	return wire.ChatReadonlyApprove{
		OperationId:           id,
		ConfirmedPrincipalKey: key,
		Observation: wire.BrowserAccountObservation{
			State:            "observed",
			Source:           "provider-session-v1",
			PrincipalKey:     key,
			ObservedAtMillis: "1",
			ExpiresAtMillis:  "20",
		},
	}
}

func TestAnApprovalIsTakenWhole(t *testing.T) {
	owner := &owned{}
	out := call(t, owner, "approve", "envelope", confirmation())
	want := readsvc.ApprovePreviewCommand{
		OperationID:  "envelope",
		ID:           id,
		PrincipalKey: key,
		Seen: approval.AccountObservation{
			State:            "observed",
			Source:           "provider-session-v1",
			PrincipalKey:     key,
			ObservedAtMillis: 1,
			ExpiresAtMillis:  20,
		},
	}
	if out.Status != "ok" || string(out.Data) != "{}" || owner.said != want {
		t.Fatal(out, owner.said)
	}
}
