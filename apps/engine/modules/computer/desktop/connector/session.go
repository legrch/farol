package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/transport/desktop"
)

// Session is the connector session methods: the health and polling observations
// of the one slot and its verification. The connector passes the operations; the
// session service decides every step, and the adapter only parses the request and
// shapes the outcome. No method opens or closes the slot: StartSession does, for
// the owner of the connector's starts and stops.
type Session struct {
	// Health and Polling observe the current slot.
	Health  func(context.Context, session.HealthQuery) (*session.HealthResult, error)
	Polling func(context.Context, session.PollingQuery) (*session.PollingResult, error)
	// Verify and ObserveVerification prove and observe the slot; they
	// disclose the state VerificationState built.
	Verify              func(context.Context, session.VerifyCommand) (*session.VerifyResult, error)
	ObserveVerification func(context.Context, session.ObserveVerificationQuery) (*session.ObserveVerificationResult, error)
}

// Methods names the three inherited host-pipe methods. None is concurrent.
func (a Session) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.connector.health":       a.healthMethod(),
		"computer.connector.polling":      a.pollingMethod(),
		"computer.connector.verification": a.verificationObservationMethod(nil),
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
