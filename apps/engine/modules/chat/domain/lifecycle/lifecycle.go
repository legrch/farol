// Package lifecycle holds the refusals of the owner of the live turns, in the
// words its callers already see.
package lifecycle

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid     Code = "CHAT_LIFECYCLE_INVALID"
	Unavailable Code = "CHAT_LIFECYCLE_UNAVAILABLE"
	Mismatch    Code = "CHAT_LIFECYCLE_MISMATCH"
	Busy        Code = "CHAT_LIFECYCLE_BUSY"
	Unsettled   Code = "CHAT_LIFECYCLE_UNSETTLED"
	Cancelled   Code = "CHAT_LIFECYCLE_CANCELLED"
	Frozen      Code = "CHAT_LIFECYCLE_FROZEN"
)
