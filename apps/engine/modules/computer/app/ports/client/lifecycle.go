package client

// MemberLifecycle is what a process that serves a connector says of its own
// end to the calls it has taken.
type MemberLifecycle interface {
	// Enter takes one call in, and gives nil once no new call is taken. The
	// returned func ends the call; the process waits for it before it leaves.
	Enter() func()
	// Stopping says that a Stop was heard, or that nothing can be heard of one.
	Stopping() bool
	// Closing says that the process takes no new call.
	Closing() bool
	// Overdue is closed when the calls still under way are to be answered without
	// their outcome.
	Overdue() <-chan struct{}
	// EffectUnknown says that an effect of this connection has no known outcome.
	// The departure from the launch root has to tell it. It may be said again.
	EffectUnknown()
}
