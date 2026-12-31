// Package approval holds the classification codes and bounds of one explicit
// local account approval. The application service and the model adapter both
// use these exact values, so a code keeps one identity wherever it is produced
// or matched.
package approval

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid     Code = "CHAT_ACCOUNT_APPROVAL_INVALID"
	Mismatch    Code = "CHAT_ACCOUNT_APPROVAL_MISMATCH"
	Unavailable Code = "CHAT_ACCOUNT_APPROVAL_UNAVAILABLE"
	Stale       Code = "CHAT_ACCOUNT_APPROVAL_STALE"
	Cancelled   Code = "CHAT_ACCOUNT_APPROVAL_CANCELLED"
	Capacity    Code = "CHAT_ACCOUNT_APPROVAL_CAPACITY"

	MaxApprovalIDs      = 1024
	MaxObservationAgeMs = uint64(5000)
)

// AccountObservation is snapshot evidence, never approval authority. Observed
// requires provider-session-v1, a 64-character lowercase hex principal key, and
// positive JavaScript-safe millisecond times. Unknown carries no principal or
// time authority, even if those fields are populated. The trusted observer hashes
// BOTH provider user and account identity outside this policy.
type AccountObservation struct {
	State, Source, PrincipalKey       string
	ObservedAtMillis, ExpiresAtMillis uint64
}
