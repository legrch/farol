package updater

// The handoff frame phases the updaters send. They equal the protocol owner's
// wire constants.
const (
	// ClosedPredecessorReady is the closed updater's one ready frame.
	ClosedPredecessorReady = "closed_predecessor_ready"
	// WaitingForExit is the live updater's one frame: the desktop may quit.
	WaitingForExit = "waiting_for_exit"
	// RefusedPhase is the one refused frame of a clean pre-ACK refusal.
	RefusedPhase = "refused"
)
