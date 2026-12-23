package connector

// TunnelObservation is a terminal observation of one tunnel process; nil while
// nothing was seen.
type TunnelObservation struct {
	State             string `json:"state"`
	RuntimeGeneration string `json:"runtimeGeneration"`
}

// Verdict is one passive transport sample.
type Verdict string

const (
	TransportHealthy     Verdict = "healthy"
	TransportUnreachable Verdict = "unreachable"
	TransportExited      Verdict = "exited"
	TransportUnknown     Verdict = "unknown"
)

// TransportVerdict reads a sample. An observation of another runtime or of
// unknown outcome is unknown, never unreachable: only a known exit or a failed
// health check may lead to recovery.
func TransportVerdict(terminal *TunnelObservation, runtimeGeneration string, healthy bool) Verdict {
	if terminal != nil {
		switch {
		case terminal.RuntimeGeneration != runtimeGeneration, terminal.State == "outcome_unknown":
			return TransportUnknown
		case terminal.State == "exited":
			return TransportExited
		}
	}
	if healthy {
		return TransportHealthy
	}
	return TransportUnreachable
}
