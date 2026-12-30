package lifecycle

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid      Code = "CHAT_LIFECYCLE_INVALID"
	Unavailable  Code = "CHAT_LIFECYCLE_UNAVAILABLE"
	errMismatch  Code = "CHAT_LIFECYCLE_MISMATCH"
	Busy         Code = "CHAT_LIFECYCLE_BUSY"
	Unsettled    Code = "CHAT_LIFECYCLE_UNSETTLED"
	errCancelled Code = "CHAT_LIFECYCLE_CANCELLED"
	errFrozen    Code = "CHAT_LIFECYCLE_FROZEN"
)
