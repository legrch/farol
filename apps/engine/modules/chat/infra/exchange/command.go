package exchange

import "github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"

// bounds is the lease a command acts under and its deadline. It is false for a
// command that is none.
func bounds(command bridge.Command) (lease bridge.Lease, deadlineMillis uint64, ok bool) {
	switch c := command.(type) {
	case bridge.PrepareCommand:
		return c.Lease, c.DeadlineMillis, true
	case bridge.VerifySendCommand:
		return c.Binding.Lease, c.DeadlineMillis, true
	case bridge.SendCommand:
		return c.Binding.Lease, c.DeadlineMillis, true
	case bridge.ObserveCommand:
		return c.Binding.Lease, c.DeadlineMillis, true
	case bridge.CancelCommand:
		return c.Binding.Lease, c.DeadlineMillis, true
	case bridge.DisposeCommand:
		return c.Lease, c.DeadlineMillis, true
	}
	return bridge.Lease{}, 0, false
}
