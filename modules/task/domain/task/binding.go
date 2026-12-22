package task

// CurrentBinding projects an already admitted coding task and its exact current
// turn from the trusted lifecycle owner. SessionID is the Farol authority session,
// not a Codex thread or Claude session. Provider lineage is a separate fact.
type CurrentBinding struct {
	OwnerID, SessionID, TaskID string
	TaskEpoch                  uint64
	ParticipantID, TurnID      string
}
