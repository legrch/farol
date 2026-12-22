// Package approval holds the classification codes and bounds of one explicit
// local account approval. The application service and the model adapter both
// use these exact values, so a code keeps one identity wherever it is produced
// or matched.
package approval

type Code string

func (c Code) Error() string { return string(c) }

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
