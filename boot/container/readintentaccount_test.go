package container

import (
	"strings"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
)

func readAccountInput(a computerpeer.IntentReceipt) readAccountConfirmation {
	return readAccountConfirmation{Admission: a, ConfirmedPrincipalKey: strings.Repeat("c", 64), Observation: wire.BrowserAccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: "1", ExpiresAtMillis: "100"}}
}
