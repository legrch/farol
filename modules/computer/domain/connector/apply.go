package connector

// Apply settles a connector write the way the Settings writer commits it: live
// records the write left stale are withdrawn, a saved attachment it would
// destroy is kept, and a write that would erase an unknown outcome is refused.
// provenPending is true only for a settlement that proved the cause of the
// unknown flag.
func Apply(before, next Settings, provenPending bool) (Delta, error) {
	after := retain(before, invalidate(next))
	if after.Revision == before.Revision && !diff(next, after).Unchanged() {
		after.Revision++
	}
	if erasesUnknown(before, after, provenPending) {
		return Delta{}, RefusedUnknown
	}
	return diff(before, after), nil
}

func erasesUnknown(before, after Settings, provenPending bool) bool {
	changed := !same(before.Connector.Runtime, after.Connector.Runtime)
	cleared := before.Connect.OutcomeUnknown && !after.Connect.OutcomeUnknown
	if before.Connector.runtimeUnknown() && (changed || cleared) {
		return true
	}
	// A pending app check is independent of the local connector lifecycle, so
	// the runtime may move under it while the check stays pending.
	held := before.Connector.AppPending() && after.Connector.AppPending()
	return before.Connect.OutcomeUnknown && (changed && !held || cleared && !provenPending)
}
