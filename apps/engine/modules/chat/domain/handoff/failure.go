// Package handoff holds the classification codes of Chat's handoff: the clean
// retirement chain and the empty-profile recovery that builds on it. The
// application service and the recovery infrastructure both return these exact
// values, so a code keeps one identity wherever it is produced or matched.
package handoff

// Code is a handoff failure code; its text is the code itself.
type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid   Code = "CHAT_HANDOFF_INVALID"
	Refused   Code = "CHAT_HANDOFF_REFUSED"
	Nonempty  Code = "CHAT_HANDOFF_NONEMPTY"
	Unknown   Code = "CHAT_HANDOFF_UNKNOWN"
	Cancelled Code = "CHAT_HANDOFF_CANCELLED"
)
