package client

// AccountClock is injected and sampled under the owner's Gate. Implementations
// must perform no IO and must not reenter the owner.
type AccountClock interface {
	NowMillis() uint64
}
