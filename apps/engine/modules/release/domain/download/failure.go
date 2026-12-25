// Package download holds the pure rules of one update request: what an answer's
// status and headers say, and how a request, a download or its staged file ended.
package download

import "github.com/legrch/farol/apps/engine/modules/release/domain/selection"

// Reason is the diagnostic word beside a refusal. Nothing is decided from it.
type Reason string

const (
	ReasonAddress  Reason = "invalid_url"
	ReasonRedirect Reason = "redirect"
	ReasonStatus   Reason = "http_status"
	ReasonNetwork  Reason = "network"
	// ReasonTrust is a request not made, because the environment names other
	// certificates to trust than the system's.
	ReasonTrust     Reason = "trust"
	ReasonCancelled Reason = "cancelled"
	ReasonTimeout   Reason = "timeout"
	ReasonLength    Reason = "content_length"
	ReasonEncoding  Reason = "content_encoding"
	ReasonStream    Reason = "stream"
	ReasonLimit     Reason = "limit"
	ReasonState     Reason = "private_state"
	ReasonCleanup   Reason = "stage_cleanup"
	ReasonHandle    Reason = "invalid_handle"
	ReasonDisk      Reason = "disk_full"
	ReasonCapacity  Reason = "stage_capacity"
	ReasonVerify    Reason = "verification"
)

// Failure is a request, a download or a staged file that did not end well.
// RetryAt is when GitHub's limit ends, in milliseconds, zero without one.
// Unknown says that what is on disk was not established: nothing there may then
// be removed or used on the strength of this operation.
type Failure struct {
	Refusal selection.Refusal
	Reason  Reason
	RetryAt int64
	Unknown bool
}

func (f *Failure) Error() string { return string(f.Refusal) + ": " + string(f.Reason) }

// Refuse is a known failure.
func Refuse(refusal selection.Refusal, reason Reason) *Failure {
	return &Failure{Refusal: refusal, Reason: reason}
}

// Uncertain is a failure that leaves the state of the staged file unknown.
func Uncertain(reason Reason) *Failure {
	return &Failure{Refusal: selection.Interrupted, Reason: reason, Unknown: true}
}
