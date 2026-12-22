package connector

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/session"
	"github.com/legrch/farol/transport/desktop"
)

// Session is the connector session methods: Open and Close of the one slot,
// its health and polling observations, and its verification. The connector
// passes the operations; the session service decides every step, and the adapter only
// parses the request and shapes the outcome.
type Session struct {
	// Open and Close validate the decoded wire request again and hand the
	// slot's Open or Close to the session service.
	Open  func(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error)
	Close func(ctx context.Context, operation string, in wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error)
	// Health and Polling observe the current slot.
	Health  func(context.Context, session.HealthQuery) (*session.HealthResult, error)
	Polling func(context.Context, session.PollingQuery) (*session.PollingResult, error)
	// Verify and ObserveVerification prove and observe the slot; they
	// disclose the state VerificationState built.
	Verify              func(context.Context, session.VerifyCommand) (*session.VerifyResult, error)
	ObserveVerification func(context.Context, session.ObserveVerificationQuery) (*session.ObserveVerificationResult, error)
}

// Methods names the five inherited host-pipe methods. None is concurrent.
func (a Session) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.connector.health":       a.healthMethod(),
		"computer.connector.polling":      a.pollingMethod(),
		"computer.connector.verification": a.verificationObservationMethod(nil),
		"computer.connector.open":         {Handle: a.open},
		"computer.connector.close":        {Handle: a.close},
	}
}

// SlotMethods names the three verification methods of the connector socket
// that slot published. None is concurrent.
func (a Session) SlotMethods(slot session.SlotHandle) map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.connector.verify":          a.verificationMethodFor(slot, false),
		"computer.connector.catalogueverify": a.verificationMethodFor(slot, true),
		"computer.connector.verification":    a.verificationObservationMethod(slot),
	}
}
