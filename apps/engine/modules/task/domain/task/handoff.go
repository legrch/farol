package task

// HandoffRights select connector methods. Create alone adds no other controls.
type HandoffRights struct{ See, Create, Control bool }

// Creates selects the start method independently of later controls.
func (r HandoffRights) Creates() bool {
	return r.Create || r.Control
}

// Controls selects message, continue and stop as well.
func (r HandoffRights) Controls() bool { return r.Control }

// Starts selects the measurements needed to qualify a start.
func (r HandoffRights) Starts() bool {
	return r.See && r.Creates()
}
