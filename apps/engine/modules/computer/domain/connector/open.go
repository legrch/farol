package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

// OpenCommand opens the backend lifetime's connector slot. The caller has
// already validated the request's wire shape; the caller supplies exact
// acknowledged Settings provenance, never workspaces, capabilities or
// execution IDs. LifecycleRoot is absent when nil. RecoveryFrom names the closed
// slot an automatic recovery Open replaces.
type OpenCommand struct {
	OperationID         string
	Publication         identity.Publication
	RuntimeID           string
	ConnectorGeneration string
	LaunchDigest        string
	LifecycleRoot       *string
	RecoveryFrom        *identity.Binding
}

// Shaped reports a command within the limits of the values it names. A
// lifecycle root has none: the codec judges it.
func (c OpenCommand) Shaped() bool {
	return c.Publication.Valid() && identity.ValidID(c.RuntimeID) && identity.ValidDecimal(c.ConnectorGeneration) &&
		ValidDigest(c.LaunchDigest) &&
		(c.RecoveryFrom == nil || c.RecoveryFrom.Valid())
}

// Unpublished is the failure of an Open which published nothing: every one
// before the first possible participant publication, and no other. It says
// nothing of an earlier Open, whose slot may be what refused this one.
type Unpublished struct{ Cause error }

func (e *Unpublished) Error() string {
	return e.Cause.Error()
}

func (e *Unpublished) Unwrap() error { return e.Cause }
