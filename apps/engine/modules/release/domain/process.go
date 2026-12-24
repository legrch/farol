package domain

type ProcessProbeFailureKind uint8

const (
	ProcessProbeUnknown ProcessProbeFailureKind = iota
	ProcessProbeInput
	ProcessProbeCanceled
	ProcessProbeDeadline
	ProcessProbeCleanupUnknown
	ProcessProbeStartFailure
)

// A timeout or uncertain child cleanup remains distinct from a completed
// negative observation. Future helper composition must retain that distinction
// when mapping terminal refused versus unknown states.
type ProcessProbeFailure struct{ Kind ProcessProbeFailureKind }

func (f *ProcessProbeFailure) Error() string { return "release_process_observation_failed" }
