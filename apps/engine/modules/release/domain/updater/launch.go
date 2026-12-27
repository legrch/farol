package updater

// LaunchDecision describes one apply attempt. The zero value keeps admission
// and forbids replay. Neither a handoff nor a refusal is proof of installation.
type LaunchDecision uint8

const (
	LaunchUnknown LaunchDecision = iota
	MayQuit
	Transferred
	Applied
	NeverStarted
	RefusedBeforeMutation
)

// LaunchExit is present only after observing the original process close or
// receiving the launcher's no-process result. A nil Code is distinct from 0.
type LaunchExit struct {
	Code                  *int
	Signal, ProtocolError string
	Terminal              *Outcome
}

// Launch is the transport's observation of one attempt. The adapter verifies
// the complete frame against the pinned request before setting Correlated.
// A write to the continuation pipe alone does not establish a closed update.
type Launch struct {
	OperationID, Status, Reason string
	PID                         *int
	Closed, Correlated          bool
	Phase                       string
	Released, Continued         bool
	Exit                        *LaunchExit
}

// NotStarted is the proof that no helper process ever ran. Code is the negative
// error number of a refused spawn, and nil when the launch ended before it.
type NotStarted struct {
	Reason string
	Code   *int
}

func (n *NotStarted) Error() string { return n.Reason }

// Launch is the observation of this attempt for Decide.
func (n *NotStarted) Launch(operationID string) Launch {
	return Launch{OperationID: operationID, Status: "not_started", Reason: n.Reason, Exit: &LaunchExit{Code: n.Code, ProtocolError: n.Reason}}
}

// NoProcessReason recognizes only the persisted apply refusals that identify
// an attempt which never started. It never grants permission to retry.
func NoProcessReason(reason string) bool {
	switch reason {
	case "helper_spawn_failed", "helper_preflight_failed", "helper_go_core_required",
		"owner_home_invalid", "promotion_lease_unconfirmed", "spawn_record_required",
		"helper_lifetime_unavailable", "quit_deadline_expired", "quit_effect_not_allowed":
		return true
	}
	return false
}

// Decide uses only evidence for this attempt. A negative spawn error is not
// a helper exit, and a refused acknowledgement still needs the matching exit.
func (l Launch) Decide() LaunchDecision {
	if !ID(l.OperationID) {
		return LaunchUnknown
	}
	e := l.Exit
	if l.Status == "not_started" {
		if !NoProcessReason(l.Reason) || l.PID != nil || l.Correlated || l.Phase != "" || l.Released || l.Continued ||
			e == nil || e.Signal != "" || e.Terminal != nil || e.ProtocolError != l.Reason {
			return LaunchUnknown
		}
		if l.Reason == "helper_spawn_failed" {
			if e.Code != nil && *e.Code < 0 {
				return NeverStarted
			}
		} else if e.Code == nil {
			return NeverStarted
		}
		return LaunchUnknown
	}
	if !l.Correlated || l.PID == nil || *l.PID <= 1 {
		return LaunchUnknown
	}
	if e != nil && (e.Signal != "" || e.ProtocolError != "" || e.Code == nil || e.Terminal == nil || e.Terminal.OperationID != l.OperationID) {
		return LaunchUnknown
	}
	if l.Status == "refused" {
		if l.Phase == RefusedPhase && !l.Released && !l.Continued && Code(l.Reason) && e != nil && *e.Code == 70 && e.Terminal.Kind == Refused && e.Terminal.Phase == RefusedPhase && e.Terminal.Code == l.Reason {
			return RefusedBeforeMutation
		}
		return LaunchUnknown
	}
	if l.Reason != "" {
		return LaunchUnknown
	}
	if !l.Closed {
		if l.Status == "ready" && l.Phase == WaitingForExit && !l.Released && !l.Continued && e == nil {
			return MayQuit
		}
		return LaunchUnknown
	}
	if l.Phase != ClosedPredecessorReady || !l.Released || !l.Continued {
		return LaunchUnknown
	}
	if l.Status == "continued" && e == nil {
		return Transferred
	}
	if l.Status == "terminal" && e != nil && *e.Code == 0 && e.Terminal.Kind == Succeeded && e.Terminal.Phase == "verified" && e.Terminal.Code == "" {
		return Applied
	}
	return LaunchUnknown
}
