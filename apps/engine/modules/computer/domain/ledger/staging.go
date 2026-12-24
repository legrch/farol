package ledger

// StagingEligible reports whether a prior record lets a self-test stage its
// scratch beside it. A settled record without a process is enough. A process
// record must also be settled with its captured result published, collected
// and cancelled with certainty and its group cleanup confirmed; a writable
// one must have its descendants confirmed gone too, since an escaped writer
// could reach a future scratch directory. A process without a captured
// result qualifies only when it failed before its engine was constructed.
func StagingEligible(e Entry) bool {
	if e.Missing {
		return false
	}
	if e.Process == nil {
		return e.Phase == Settled
	}
	if e.Phase != Settled {
		return false
	}
	p := e.Process
	if !p.Result {
		return !p.Service && e.Failed
	}
	if !p.Published || p.CollectionFailed || p.CancelUnknown || !p.GroupConfirmed {
		return false
	}
	return !p.Write || p.DescendantConfirmed
}

// CleanupEligible reports whether a prior record lets a self-test run remove
// its fixture. Own is whether the record belongs to that run: a process the
// run itself started must have its descendants confirmed gone, even when it
// was read-only.
func CleanupEligible(e Entry, own bool) bool {
	if !StagingEligible(e) {
		return false
	}
	if !own || e.Process == nil || !e.Process.Result {
		return true
	}
	return e.Process.DescendantConfirmed
}

// ProcessSettled reports a process record settled with its collection,
// cancellation and publication all certain.
func ProcessSettled(e Entry) bool {
	return !e.Missing && e.Process != nil && e.Phase == Settled && !e.Process.CollectionFailed && !e.Process.CancelUnknown && e.Process.Published
}
