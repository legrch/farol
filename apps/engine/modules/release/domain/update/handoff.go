package update

const handoffUnknown = "UPDATE_HANDOFF_UNKNOWN"

func (t *turn) restart(ticket ticket, confirmation bool, version string) {
	permitted := t.view.BlockedBy == "" || confirmation && confirmable(t.view.BlockedBy)
	if t.closing() || t.lane.busy || t.view.Phase != Ready || !permitted || !t.retained ||
		confirmation && (version != t.ready.Version || version != t.view.Version) {
		t.done(ticket)
		return
	}
	previous := t.view
	t.begin(restarting, ticket)
	t.lane.previous = previous
	if confirmation {
		t.lane.confirmed = version
	}
	t.present(View{Phase: Applying, Version: t.ready.Version}, announced)
}

// understood is the status of a handoff answer. An empty status is an answer
// that says neither accepted nor a refusal with its code.
func understood(handoff Handoff) HandoffStatus {
	switch {
	case handoff.Status == Accepted:
		return Accepted
	case (handoff.Status == Blocked || handoff.Status == Unknown) && handoff.Code != "":
		return handoff.Status
	default:
		return ""
	}
}

func (t *turn) restarted(answer Answer) {
	handoff, ok := answer.(Handoff)
	if !ok {
		t.thrown()
		return
	}
	switch understood(handoff) {
	case Accepted:
		t.finish(false)
	case Blocked:
		t.present(View{Phase: Ready, Version: t.view.Version, Deferred: true, BlockedBy: handoff.Code}, published)
	case Unknown:
		t.present(failedView(handoff.Code, true), published)
	default:
		// The helper may already have accepted the handoff.
		t.present(failedView(handoffUnknown, true), published)
	}
}

// installsByItself is what installWhenIdle will do with this package, for the
// view to say.
func (s State) installsByItself() bool {
	return s.view.Phase == Ready && !s.deferredByUser &&
		s.automatic.Status == Confirmed && s.automatic.Enabled && s.automatic.Scope == DownloadAndInstall &&
		(s.view.BlockedBy == "" || retryable(s.view.BlockedBy))
}

// installWhenIdle restarts into a ready package when the choice covers
// installing. It repeats only blocks that precede installer dispatch; unknown
// handoff and release states are never repeated by the timer.
func (t *turn) installWhenIdle() {
	if t.lane.busy || t.closing() || t.write.wait.ID != 0 || !t.installsByItself() {
		return
	}
	blocked := t.view.BlockedBy
	t.view.BlockedBy = ""
	t.restart(internal(Restart), false, "")
	t.lane.blocked = blocked
}
