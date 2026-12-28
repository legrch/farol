package repo

import "context"

// DeliveryIdentity is selected by trusted composition. Generation is the current
// computer publication, not a replacement for the original pending generation.
type DeliveryIdentity struct {
	ProfileID, OwnerID, ComputerID string
	Generation                     uint64
}

// DeliveryPending persists correlation only. Edit text remains in a live Permit.
type DeliveryPending struct {
	Backend                                           string // Exactly go-owner-v2, matching the existing pending tuple.
	OperationID, ProfileID, WorkspaceID, RelativePath string
	ComputerGeneration                                uint64
	BeforeSHA256, SubmittedAt                         string // Raw SHA and injected UTC RFC3339 timestamp.
}

// DeliverySnapshot is what a store of the delivery holds at one read.
type DeliverySnapshot struct {
	Revision uint64
	Current  DeliveryIdentity
	Pending  *DeliveryPending
	// True only for verified=null, reachable=unknown, outcomeUnknown=true
	// and the fixed "checking folder access" guidance, not merely verified=null.
	VerificationInvalidated bool
	// The folder that passed its check, empty for none. An invalidation withdraws
	// that, so after one it names the folder that was checked again.
	Checked string
	// Every approved folder, with when it last passed its check, empty where no
	// check of it stands. Only a Load gives them.
	Folders map[string]string
}

// DeliveryChange replaces the pending edit of exactly what was read.
type DeliveryChange struct {
	InvalidateVerification bool             // One-way request; never reverify or widen authority.
	Expected               DeliverySnapshot // Revision, current identity and exact previous pending.
	Next                   *DeliveryPending
}

// DeliveryPublication is what is known of one replacement.
type DeliveryPublication uint8

const (
	DeliveryCommitted  DeliveryPublication = iota + 1
	DeliveryNotWritten                     // Proven refusal before publication; no possible write.
	DeliveryUnknown
)

// DeliverySaved is the answer of one replacement.
type DeliverySaved struct {
	Publication DeliveryPublication
	Readback    *DeliverySnapshot // Required only for DeliveryCommitted: exact durable readback.
}

// DeliveryStore is a narrow mechanical CAS over the existing single
// configuration writer. It must preserve every unrelated value, and reject an
// expected-value mismatch before writing. DeliveryCommitted requires exact
// readback in the same call; error, lost reply or unproved refusal is
// DeliveryUnknown, never DeliveryNotWritten. Legacy/unrepresentable pending must
// be a Load error, never projected as nil. InvalidateVerification mechanically
// applies the exact one-way projection; Next=nil clears pending only and
// preserves the existing invalidation. Ports run under the delivery owner's gate
// and must not reenter it.
type DeliveryStore interface {
	Load(context.Context) (DeliverySnapshot, error)
	CompareAndSet(context.Context, DeliveryChange) (DeliverySaved, error)
}
