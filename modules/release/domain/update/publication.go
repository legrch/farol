package update

const noticeUnknown = "UPDATE_NOTICE_OUTCOME_UNKNOWN"

// phaseAfter is what the lane does when its publication returns.
type phaseAfter uint8

const (
	// announced precedes the operation's effect.
	announced phaseAfter = iota + 1
	// published follows the effect's result; a failure makes an unfenced result
	// unknown and leaves a fenced one as it is.
	published
	// handled is the last publication; a failure is the caller's.
	handled
	// recorded is startup truth, which a failed publication cannot replace.
	recorded
	// withdrawn restores the view an unasked operation left. Nothing was sent,
	// so no failure of it fails the command.
	withdrawn
)

// seen is the outstanding notice acknowledgement.
type seen struct {
	wait   Effect
	ticket ticket
}

func bearing(phase Phase) bool {
	return phase == Available || phase == Ready || phase == Failed
}

// present makes view current, lets the notice owner label it and publishes it.
func (t *turn) present(view View, after phaseAfter) {
	switch view.Phase {
	case Available, Ready, Recovery, Applying:
		t.versioned, t.noticeVersion = true, view.Version
	}
	t.view = view
	t.lane.shown, t.lane.after = view, after
	if t.closing() {
		t.presented(true)
		return
	}
	if view.Phase == Available || view.Phase == Ready || view.Phase == Idle && view.Checked {
		t.failureReused = false
		if t.noticeBlocked == "" && t.ports.FailureResolved {
			t.send(Effect{Kind: ResolveFailure})
			return
		}
	}
	t.label()
}

func (t *turn) label() {
	if t.closing() {
		t.presented(true)
		return
	}
	if t.ports.Notice && bearing(t.lane.shown.Phase) {
		if t.noticeBlocked == "" {
			shown := t.lane.shown
			t.send(Effect{
				Kind: DescribeNotice, View: shown, Versioned: t.versioned, Version: t.noticeVersion,
				Reuse: !t.initialized || t.failureReused,
			})
			return
		}
		t.attach(Notice{Key: "unconfirmed", BlockedBy: t.noticeBlocked})
	}
	t.publish()
}

func (t *turn) attach(notice Notice) {
	view := t.lane.shown
	view.Noticed, view.Notice = true, notice
	t.view = view
	if view.Phase == Failed {
		t.failureReused = true
	}
}

func (t *turn) publish() {
	if t.closing() {
		t.presented(true)
		return
	}
	t.send(Effect{Kind: Publish, View: t.View()})
}

// blockNotices fences notice commands for this lifetime. The write may have
// reached disk, so it is never retried.
func (t *turn) blockNotices(answer Answer) {
	t.noticeBlocked = noticeUnknown
	switch value := answer.(type) {
	case Expired:
		t.abandon(noticeUnknown)
	case Refused:
		if value.Code != "" {
			t.noticeBlocked = value.Code
		}
	}
}

func (t *turn) resolved(answer Answer) {
	if _, done := answer.(Done); !done {
		t.blockNotices(answer)
	}
	t.label()
}

func (t *turn) described(answer Answer) {
	notice, ok := answer.(Notice)
	if !ok {
		t.blockNotices(answer)
		notice = Notice{Key: "unconfirmed", BlockedBy: t.noticeBlocked}
	} else if notice.BlockedBy != "" {
		t.noticeBlocked = notice.BlockedBy
	}
	t.attach(notice)
	t.publish()
}

// presented continues the lane after a publication.
func (t *turn) presented(ok bool) {
	after := t.lane.after
	t.lane.after = 0
	switch after {
	case announced:
		switch {
		case !ok:
			t.thrown()
		case t.closing():
			t.finish(false)
		default:
			t.dispatch()
		}
	case published:
		switch {
		case ok:
			t.finish(false)
		case t.view.Phase == Failed && t.view.RecoveryRequired:
			// The result is classified and fenced, so nothing replaces it. Only
			// its publication is sent again.
			t.lane.after = handled
			t.publish()
		default:
			t.thrown()
		}
	case handled:
		t.finish(!ok)
	case recorded:
		t.initializedNow()
	case withdrawn:
		t.finish(false)
	}
}

// acknowledgeable is whether the current view permits marking this key seen.
func acknowledgeable(view View, key string) bool {
	if !bearing(view.Phase) || !view.Noticed || view.Notice.Key != key || view.Notice.Seen || view.Notice.BlockedBy != "" {
		return false
	}
	return !(view.Phase == Failed && Unresolved(view.Code)) && !(view.Phase == Ready && Unresolved(view.BlockedBy))
}

func (t *turn) acknowledge(ticket ticket, key string) {
	if t.closing() || t.seen.wait.ID != 0 || t.noticeBlocked != "" || !t.initialized || !t.ports.NoticeSeen ||
		!acknowledgeable(t.view, key) {
		t.done(ticket)
		return
	}
	t.seen = seen{wait: t.issue(Effect{Kind: MarkSeen, Key: key}), ticket: ticket}
}

func (t *turn) acknowledged(answer Answer) {
	ended := t.seen
	t.seen = seen{}
	_, confirmed := answer.(Done)
	if !confirmed {
		t.blockNotices(answer)
	}
	// Update commands may have advanced the view. Mark only the still current
	// notice, never restore the earlier phase.
	if t.view.Noticed && t.view.Notice.Key == ended.wait.Key {
		t.view.Notice.Seen, t.view.Notice.BlockedBy = confirmed, t.noticeBlocked
		if !t.closing() {
			t.tell(Effect{Kind: Publish, View: t.View()})
		}
	}
	t.done(ended.ticket)
}
