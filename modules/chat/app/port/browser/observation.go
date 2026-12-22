package browser

type Observation struct {
	ProviderConversationID         string
	Binding                        Binding
	Sequence, ObservedAtMillis     uint64
	Kind, Text, Code               string
	UserTurnID, ReplyID, SegmentID string
}
