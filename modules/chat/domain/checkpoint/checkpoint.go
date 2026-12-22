// Package checkpoint holds the classification codes of bounded context
// selection. The application service and the source adapter both return these
// exact values, so a code keeps one identity wherever it is produced or matched.
package checkpoint

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid            Code = "CHAT_CHECKPOINT_INVALID"
	Unavailable        Code = "CHAT_CHECKPOINT_UNAVAILABLE"
	Conflict           Code = "CHAT_CHECKPOINT_CONFLICT"
	Capacity           Code = "CHAT_CHECKPOINT_CAPACITY"
	PublicationUnknown Code = "CHAT_CHECKPOINT_PUBLICATION_UNKNOWN"
	SummaryFailed      Code = "CHAT_CHECKPOINT_SUMMARY_FAILED"
	PublishRefused     Code = "CHAT_CHECKPOINT_PUBLISH_REFUSED"
)
