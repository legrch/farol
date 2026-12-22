package port

// AccountScope is independently pinned by trusted composition, including the
// backend incarnation. It is not inferred from a request or a provider snapshot.
type AccountScope struct {
	ProfileID, BackendGeneration, OwnerID, SessionID string
}

// AccountClock is injected and sampled under the owner's Gate. Implementations
// must perform no IO and must not reenter the owner.
type AccountClock interface {
	NowMillis() uint64
}

// AccountApproval is an independent immutable value projection, not a capability.
// Copying or decoding it cannot mint a private current Grant.
type AccountApproval struct {
	Scope        AccountScope
	ApprovalID   string
	Revision     uint64
	PrincipalKey string
}
