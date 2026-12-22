package update

// consented is whether the operation may still send its effect. A caller's own
// command stands; work the machine started needs its consent at this moment,
// because a choice may have changed while the announcement was out.
func (t *turn) consented() bool {
	if t.lane.ticket.call != 0 {
		return true
	}
	switch t.lane.op {
	case downloading:
		return t.mayDownload()
	case restarting:
		return t.mayInstall()
	default:
		return true
	}
}

// withdraw returns an unasked operation to where it started. Nothing left, so
// its chain ends without an error.
func (t *turn) withdraw() {
	view := t.lane.previous
	switch t.lane.op {
	case downloading:
		t.available = t.lane.expected
	case restarting:
		view.BlockedBy = t.lane.blocked
	}
	t.present(view, withdrawn)
}

// dispatch sends the operation's effect after its announcement.
func (t *turn) dispatch() {
	if !t.consented() {
		t.withdraw()
		return
	}
	t.lane.sent = true
	switch t.lane.op {
	case checking:
		t.send(Effect{Kind: Discover})
	case downloading:
		t.send(Effect{Kind: Transfer})
	case importing:
		t.send(Effect{Kind: Import})
	case restarting:
		t.send(Effect{Kind: Apply, Package: t.ready, Confirmed: t.lane.confirmed})
	case restoring:
		t.send(Effect{Kind: RestorePrevious, Action: t.lane.action})
	}
}

// thrown is what an unclassified failure leaves behind. An effect that may have
// left is unknown and requires recovery; one that did not leaves the previous
// view. Discovery is a read, so losing it fences nothing.
func (t *turn) thrown() {
	var code string
	switch t.lane.op {
	case checking:
		t.present(failedView("UPDATE_CHECK_FAILED", false), handled)
		return
	case downloading:
		code = "UPDATE_STAGING_OUTCOME_UNKNOWN"
		if !t.lane.sent {
			t.available = t.lane.expected
		}
	case skipping:
		code = "UPDATE_SKIP_OUTCOME_UNKNOWN"
	case postponing:
		code = "UPDATE_LATER_OUTCOME_UNKNOWN"
	case importing:
		code = "UPDATE_LOCAL_IMPORT_UNKNOWN"
	default:
		code = handoffUnknown
	}
	if !t.lane.sent {
		t.present(t.lane.previous, handled)
		return
	}
	t.present(failedView(code, true), handled)
}
