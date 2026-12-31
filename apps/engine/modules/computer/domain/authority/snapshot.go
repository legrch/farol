package authority

// Snapshot is a coherent participant/approval view, never two separately
// awaited snapshots. Missing participant and approval remain distinct facts.
type Snapshot struct {
	Participant *Participant
	Approval    *Approval
}
