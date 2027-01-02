// Package account holds the facts of the account approval that the turns of one
// conversation share: the scope it is pinned to and what was approved.
package account

// Scope is independently pinned by trusted composition, including the
// backend incarnation. It is not inferred from a request or a provider snapshot.
type Scope struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
	SessionID         string
}

// Approval is an independent immutable value projection, not a capability.
// Copying or decoding it cannot mint a private current Grant.
type Approval struct {
	Scope        Scope
	ApprovalID   string
	Revision     uint64
	PrincipalKey string
}
