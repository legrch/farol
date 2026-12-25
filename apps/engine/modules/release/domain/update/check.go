package update

// RecheckMilliseconds is how long the timer waits between discoveries.
const RecheckMilliseconds int64 = 6 * 60 * 60 * 1_000

// canPrepare is whether a new package may be discovered or staged.
func (t *turn) canPrepare() bool {
	return t.initialized && !t.lane.busy && !t.closing() && !t.retained &&
		t.view.Phase != Applying && t.view.Phase != Recovery &&
		!(t.view.Phase == Failed && t.view.RecoveryRequired)
}

func (t *turn) automaticEnabled() bool {
	return t.automatic.Status == Confirmed && t.automatic.Enabled
}

func (t *turn) check(ticket ticket, manual bool, next follow) {
	// A known admission refusal launched no helper. An explicit check restores
	// the restart action; restart must still acquire every live fence.
	if manual && !t.closing() && !t.lane.busy && t.view.Phase == Ready && Recheckable(t.view.BlockedBy) {
		t.begin(showing, ticket)
		t.lane.follow = next
		view := t.view
		view.BlockedBy = ""
		t.present(view, handled)
		return
	}
	if !t.canPrepare() {
		t.done(ticket)
		return
	}
	if !t.now.Read {
		t.fail(ticket)
		t.endSchedule(true)
		return
	}
	// The limit holds for the owner's own check too, which then changes nothing.
	if t.now.Milliseconds < t.limited {
		t.done(ticket)
		return
	}
	if !manual && t.checked && t.now.Milliseconds-t.lastCheck < RecheckMilliseconds {
		t.done(ticket)
		return
	}
	t.checked, t.lastCheck = true, t.now.Milliseconds
	t.begin(checking, ticket)
	t.lane.follow, t.lane.checkedAt = next, t.now.Milliseconds
	t.present(View{Phase: Checking}, announced)
}

func (t *turn) discovered(answer Answer) {
	// A lost answer still records the failed check below; any other answer of a
	// closing updater is dropped.
	if _, lost := answer.(Lost); !lost && t.closing() {
		t.finish(false)
		return
	}
	switch value := answer.(type) {
	case Refused:
		t.available, t.limited = candidate{}, value.RetryAt
		view := failedView(value.Code, fenced(value))
		view.RetryAt = value.RetryAt
		// Discovery staged nothing, so a known failure cannot revoke the
		// reconciled local predecessor.
		if !view.RecoveryRequired {
			view.RollbackVersion = t.rollback
		}
		t.present(view, published)
	case Found:
		if !value.Available {
			t.available = candidate{}
			t.present(View{Phase: Idle, Checked: true, CheckedAt: t.lane.checkedAt, RollbackVersion: t.rollback}, published)
			return
		}
		t.issued++
		t.available = candidate{serial: t.issued, version: value.Version, buildID: value.BuildID}
		t.present(View{Phase: Available, Version: value.Version, Deferred: value.Deferred, Notes: value.Notes}, published)
	default:
		t.thrown()
	}
}

// schedule is the timer entry point: discover, then retain an eligible update
// when opted in, and install it when the choice covers installing.
func (t *turn) schedule(ticket ticket) {
	if t.scheduled || t.closing() || t.lane.busy || t.write.wait.ID != 0 {
		t.done(ticket)
		return
	}
	t.scheduled, t.scheduledCall = true, ticket.call
	switch {
	case t.view.Phase == Ready:
		t.installWhenIdle()
	case !t.canPrepare():
	case t.prepareCandidate():
	default:
		t.check(internal(Check), false, follow{kind: prepareAutomatic})
	}
	t.endSchedule(false)
}

// internal marks work the machine starts itself, which no caller waits for.
func internal(command CommandKind) ticket { return ticket{command: command} }

func (t *turn) endSchedule(failed bool) {
	if !t.scheduled || t.lane.busy {
		return
	}
	t.scheduled = false
	t.complete(Completion{Call: t.scheduledCall, Command: ScheduledCheck, Failed: failed})
	t.scheduledCall = 0
}

// prepareCandidate starts the download the existing opt-in asks for.
func (t *turn) prepareCandidate() bool {
	if t.available.serial == 0 || !t.canPrepare() || !t.mayDownload() ||
		t.view.Phase != Available || t.view.Deferred || t.view.Version != t.available.version {
		return false
	}
	t.prepare(t.available)
	return true
}

// prepare downloads a candidate for an opted-in owner. A download starts from
// an existing opt-in or the explicit command and nowhere else.
func (t *turn) prepare(chosen candidate) {
	if chosen.serial == 0 || t.closing() || !t.mayDownload() ||
		t.available != chosen || t.view.Phase != Available || t.view.Deferred {
		return
	}
	t.download(internal(Download), follow{kind: installIdle})
}

// wakeAutomatic runs the check a confirmed opt-in asked for once the updater is
// quiet.
func (t *turn) wakeAutomatic() {
	if !t.wake {
		return
	}
	if t.closing() {
		t.wake = false
		return
	}
	if t.lane.busy || t.scheduled || t.write.wait.ID != 0 {
		return
	}
	t.wake = false
	if t.available.serial != 0 && t.view.Phase == Available {
		t.schedule(internal(ScheduledCheck))
	}
}
