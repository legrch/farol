package update

// offered is whether the current view is the discovered candidate.
func (t *turn) offered() bool {
	return t.view.Phase == Available && t.available.serial != 0 && t.view.Version == t.available.version
}

func (t *turn) skip(ticket ticket) {
	if t.closing() || t.lane.busy || !t.initialized || !t.offered() {
		t.done(ticket)
		return
	}
	t.begin(skipping, ticket)
	t.lane.sent = true
	t.send(Effect{Kind: SkipBuild, BuildID: t.available.buildID})
}

func (t *turn) skipped(answer Answer) {
	switch value := answer.(type) {
	case Done:
		t.available = candidate{}
		if !t.now.Read {
			t.thrown()
			return
		}
		t.present(View{Phase: Idle, Checked: true, CheckedAt: t.now.Milliseconds}, published)
	case Refused:
		t.present(failedView(value.Code, value.Recovery != NotRequired), published)
	default:
		t.thrown()
	}
}

// later postpones a Ready package for this lifetime, or records the choice for
// a discovered one.
func (t *turn) later(ticket ticket) {
	if t.view.Phase != Ready && t.view.Phase != Available || t.closing() || t.lane.busy {
		t.done(ticket)
		return
	}
	if t.view.Phase == Ready {
		t.deferredByUser = true
		t.begin(showing, ticket)
		view := t.view
		view.Deferred = true
		t.present(view, handled)
		return
	}
	if t.available.serial == 0 || t.view.Deferred {
		t.done(ticket)
		return
	}
	previous := t.view
	t.begin(postponing, ticket)
	t.lane.sent, t.lane.previous = true, previous
	t.send(Effect{Kind: DeferBuild, BuildID: t.available.buildID})
}

func (t *turn) postponed(answer Answer) {
	switch value := answer.(type) {
	case Done:
		view := t.lane.previous
		view.Deferred = true
		t.present(view, published)
	case Refused:
		t.present(failedView(value.Code, value.Recovery != NotRequired), published)
	default:
		t.thrown()
	}
}
