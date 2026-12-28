package container

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func readAccountInput(a intent.Receipt) readAccountConfirmation {
	return readAccountConfirmation{Admission: a, ConfirmedPrincipalKey: strings.Repeat("c", 64), Observation: wire.BrowserAccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: "1", ExpiresAtMillis: "100"}}
}
