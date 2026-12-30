package session

// ConcludedQuery asks what the recovery concluded of the fence.
type ConcludedQuery struct{}

// ConcludedResult has no Fence while nothing is concluded.
type ConcludedResult struct{ Fence *RecoverResult }

// Concluded answers without waiting for a recovery under way.
func (r *Recovery) Concluded(ConcludedQuery) ConcludedResult {
	if r == nil {
		return ConcludedResult{}
	}
	select {
	case <-r.concluded:
		fence := r.fence
		return ConcludedResult{Fence: &fence}
	default:
		return ConcludedResult{}
	}
}
