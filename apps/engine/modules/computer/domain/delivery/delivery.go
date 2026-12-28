// Package delivery holds the one pending edit whose answer the settings
// document remembers.
package delivery

// Identity is selected by trusted composition. Generation is the current
// computer publication, not a replacement for the original pending generation.
type Identity struct {
	ProfileID, OwnerID, ComputerID string
	Generation                     uint64
}

// Pending persists correlation only. Edit text remains in a live Permit.
type Pending struct {
	Backend                                           string // Exactly go-owner-v2, matching the existing pending tuple.
	OperationID, ProfileID, WorkspaceID, RelativePath string
	ComputerGeneration                                uint64
	BeforeSHA256, SubmittedAt                         string // Raw SHA and injected UTC RFC3339 timestamp.
}

// Snapshot is what a store of the delivery holds at one read.
type Snapshot struct {
	Revision uint64
	Current  Identity
	Pending  *Pending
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

// Change replaces the pending edit of exactly what was read.
type Change struct {
	InvalidateVerification bool     // One-way request; never reverify or widen authority.
	Expected               Snapshot // Revision, current identity and exact previous pending.
	Next                   *Pending
}

// Publication is what is known of one replacement.
type Publication uint8

const (
	Committed  Publication = iota + 1
	NotWritten             // Proven refusal before publication; no possible write.
	Unknown
)

// Saved is the answer of one replacement.
type Saved struct {
	Publication Publication
	Readback    *Snapshot // Required only for Committed: exact durable readback.
}
