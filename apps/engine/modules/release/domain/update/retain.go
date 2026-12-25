package update

// retain makes a verified package durable. Quit still settles the staging
// intent, so this runs after Close too.
func (t *turn) retain(staged Package) {
	t.lane.staged = staged
	t.send(Effect{Kind: Retain, Package: staged})
}

// refuseStaging reports a producer refusal before retention. Only a known one
// can keep the admitted package of a replacement.
func (t *turn) refuseStaging(refusal Refused) {
	recoveryRequired := fenced(refusal)
	if t.lane.replacing && !recoveryRequired {
		view := t.lane.previous
		view.BlockedBy = refusal.Code
		t.present(view, published)
		return
	}
	t.present(t.stagingFailure(refusal, recoveryRequired), published)
}

// stagingFailure is a failure after a producer or retention step; a replacement
// can never be known.
func (t *turn) stagingFailure(refusal Refused, recoveryRequired bool) View {
	view := failedView(refusal.Code, t.lane.replacing || recoveryRequired)
	view.RetryAt = refusal.RetryAt
	if !view.RecoveryRequired {
		view.RollbackVersion = t.rollback
	}
	return view
}

func (t *turn) retainedAnswer(answer Answer) {
	switch value := answer.(type) {
	case Done:
		t.ready, t.retained = t.lane.staged, true
		if t.closing() {
			t.finish(false)
			return
		}
		t.present(View{Phase: Ready, Version: t.ready.Version, Notes: t.ready.Notes}, published)
	case Refused:
		// A replacement retain was dispatched: even a known failure cannot prove
		// the original retained record is still authoritative.
		t.present(t.stagingFailure(value, fenced(value)), published)
	default:
		t.thrown()
	}
}
