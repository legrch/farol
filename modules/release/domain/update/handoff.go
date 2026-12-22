package update

const handoffUnknown = "UPDATE_HANDOFF_UNKNOWN"

func (t *turn) restart(ticket ticket, confirmation bool, version string) {
	permitted := t.view.BlockedBy == "" || confirmation && retryable(t.view.BlockedBy)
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

// restoreTarget is the version a restore action would apply, empty when the
// view does not offer it.
func restoreTarget(view View, action Action) string {
	switch {
	case action == Recover && view.Phase == Recovery:
		return view.Version
	case action == Rollback && (view.Phase == Idle || view.Phase == Failed && !view.RecoveryRequired):
		return view.RollbackVersion
	default:
		return ""
	}
}

func (t *turn) restore(ticket ticket, action Action) {
	previous := t.view
	version := restoreTarget(previous, action)
	if t.closing() || t.lane.busy || version == "" {
		t.done(ticket)
		return
	}
	t.begin(restoring, ticket)
	t.lane.previous, t.lane.action = previous, action
	t.present(View{Phase: Applying, Version: version}, announced)
}

func (t *turn) restored(answer Answer) {
	handoff, ok := answer.(Handoff)
	if !ok {
		t.thrown()
		return
	}
	switch understood(handoff) {
	case Blocked:
		// Only a view that offered the action can have started it.
		view := t.lane.previous
		if view.Phase == Failed {
			view.Code = handoff.Code
		} else {
			view.BlockedBy = handoff.Code
		}
		t.present(view, published)
	case Unknown:
		t.present(failedView(handoff.Code, true), published)
	default:
		// Accepted, or an answer not understood: the view stays applying, which
		// admits no further command.
		t.finish(false)
	}
}

// installWhenIdle restarts into a ready package when the choice covers
// installing. It repeats only blocks that precede installer dispatch; unknown
// handoff and release states are never repeated by the timer.
func (t *turn) installWhenIdle() {
	if t.deferredByUser || t.write.wait.ID != 0 || t.lane.busy || t.closing() || !t.automaticEnabled() ||
		t.automatic.Scope != DownloadAndInstall || t.view.Phase != Ready ||
		t.view.BlockedBy != "" && !retryable(t.view.BlockedBy) {
		return
	}
	t.view.BlockedBy = ""
	t.restart(internal(Restart), false, "")
}
