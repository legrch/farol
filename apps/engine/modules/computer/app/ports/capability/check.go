package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// VerificationLease is the one execution lease that encloses the final
// disclosure of a connection observation, which reads through it.
type VerificationLease interface {
	ExecutionAccessRepository
}

// ConnectorVerifier reaches the part of a slot's attachment A that a connection
// observation needs. AdmitVerification admits its catalogue lease, after
// renewing the approval as every new admission does; it never returns a typed
// nil lease.
type ConnectorVerifier[A any] interface {
	AdmitVerification(ctx context.Context, attachment A) (VerificationLease, error)
}

// ConnectorConfirmations records that ChatGPT called Farol over the connector
// of this generation. It answers nothing: what it could not write is written at
// the next call.
type ConnectorConfirmations interface {
	// Prepare reads the app choice before session admission. Call the returned
	// function once after successful disclosure and release, if present.
	Prepare(ctx context.Context, connectorGeneration string) func()
}

// CloseDigester owns the bytes of a close's receipt. An original Stop's journal
// keeps the digest and the session compares it.
type CloseDigester interface {
	CloseDigest(connector.CloseReceipt) (string, error)
}

// CheckSlot is the connector's slot as a call claims it for as long as it lasts.
// It is refused, without waiting, while a start, a drain or a change holds the
// slot, and refuses each of them until released. Checks do not refuse each
// other. Check and Hold return nil when refused.
type CheckSlot interface {
	// Check claims it for one call.
	Check() func()
	// Hold claims it for a check that lasts between its calls. A Stop under way
	// refuses it. ended is called where the owner's Stop or removal ended the
	// hold; it may not wait for a call that claims the slot.
	Hold(ended func()) func()
}
