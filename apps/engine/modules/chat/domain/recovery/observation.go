package recovery

// TerminalObservation keeps the wire values received by record-native-terminal.
type TerminalObservation struct {
	HandoffID, ReceiptDigest, AckDigest string
	BackendGeneration                   string
	HostLifetimeID, ChildLaunchID       string
	ExitCode, Signal                    string
	Forced                              bool
}

// Acknowledgement formats a canonical acknowledgement head: the values of the
// desktop wire's retirement acknowledgement.
type Acknowledgement struct {
	HandoffID     string
	ReceiptDigest string
	AckDigest     string
}
