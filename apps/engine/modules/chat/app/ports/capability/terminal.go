package capability

// TerminalObservation is the host's trusted terminal facts of one original
// child, as record-native-terminal received them: digests and the exit code
// keep their wire spellings, which the recording judges.
type TerminalObservation struct {
	HandoffID, ReceiptDigest, AckDigest string
	BackendGeneration                   string
	HostLifetimeID, ChildLaunchID       string
	ExitCode, Signal                    string
	Forced                              bool
}
