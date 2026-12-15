package port

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
)

// ConnectorSettings is the standing Settings consent a connector Open joins.
// SettingsCurrent refuses unless the publication is the current Settings
// publication; it reads no Store. RefreshApproval renews the current
// approval before a new admission and serializes itself on the
// PublicationGate, so its caller must not hold that gate. CurrentApproval
// rechecks the publication and returns a copy of the approval behind it.
type ConnectorSettings interface {
	SettingsCurrent(context.Context, connector.Publication) error
	RefreshApproval(context.Context) error
	CurrentApproval(context.Context, connector.Publication) (authority.Approval, error)
}

// PublicationGate serializes connector publication IO with the root's other
// host admission paths. HoldPublication runs fn holding the gate and
// releases it when fn returns; entry is not cancellable. The lock order is
// connector admission -> publication gate.
type PublicationGate interface {
	HoldPublication(fn func() error) error
}

// ConnectorRecoveryOrigin is what a recovery Open checks of the closed slot
// it recovers: its binding and publication, the owner and computer it was
// closed under, and the mutation ledger its Close named.
type ConnectorRecoveryOrigin struct {
	Binding     connector.Binding
	Publication connector.Publication
	OwnerID     string
	ComputerID  string
	Ledger      ConnectorLedger
}

// ConnectorRecovery qualifies one recovery Open against current consent and
// the ledger. ReserveRecovery reserves the ledger when its disposition is
// settled; the Open releases it through the origin's Ledger on every return.
// CheckRecovery rechecks the reserved ledger is still settled.
type ConnectorRecovery interface {
	ReserveRecovery(context.Context, ConnectorRecoveryOrigin) error
	CheckRecovery(context.Context, ConnectorRecoveryOrigin) error
}

// ConnectorIdentity is the exact identity of this backend lifetime as an Open
// reads it: build, profile, backend generation, owner and computer.
type ConnectorIdentity struct {
	BuildID, ProfileID, BackendGeneration, OwnerID, ComputerID string
}

// ConnectorComposition is what trusted composition selected for connector
// launches: Write when the shared mutation owner is composed, Shell when a
// shell producer is composed with it, and Foreign when the composed ledger
// belongs to another root, which refuses every Open.
type ConnectorComposition struct {
	Write, Shell, Foreign bool
}

// ConnectorHome reports this backend lifetime's identity and composition as
// they are when called.
type ConnectorHome interface {
	Identity() ConnectorIdentity
	Composition() ConnectorComposition
}

// IDs mints fresh opaque identifiers.
type IDs interface {
	NewID() (string, error)
}

// ConnectorCodec owns the host-edge shapes of an Open: whether a lifecycle
// root is a valid profile path, whether an endpoint or the opened report
// passes the wire schema, and the exact bytes of the original launch file.
type ConnectorCodec interface {
	ValidLifecycleRoot(string) bool
	ValidEndpoint(connector.Endpoint) bool
	EncodeLaunch(opened connector.Opened, lifecycleRoot, challenge string) ([]byte, error)
	ValidOpened(connector.Opened) bool
}

// ConnectorParticipant is the participant owner one Open constructs: it
// publishes or resumes the participant once, exports the execution ceiling,
// observes reconnection, and is the slot's ConnectorOwner afterwards.
type ConnectorParticipant interface {
	ConnectorOwner
	Publish(context.Context) error
	Resume(context.Context) error
	ExecutionCeiling(context.Context) (*ConnectorExecutionCeiling, error)
	Reconnect(context.Context) (*TaskBinding, error)
}

// ConnectorParts builds the host parts of one slot that the Open never
// inspects. A is the slot's attachment, built by Guard and handed back to
// every later call. S is the slot itself, which the socket handlers are bound
// to; it is temporary and goes when the handlers are rekeyed to the
// attachment (P6).
//
// Guard builds the slot's host guard for the exact host and publication.
// Owner constructs the participant owner; it performs no persistence. Route
// builds the execution route and socket methods over the published ceiling
// and returns the selected provider read the Open reports, if any. Start
// starts the slot's endpoint under the backend lifetime; the endpoint of a
// failed start is still returned. AttachRenewal makes the slot's renewal the
// root's current one, and Renew makes one bounded renewal attempt.
type ConnectorParts[A, S any] interface {
	Guard(host ConnectorHost, publication connector.Publication, fence uint64) (A, ConnectorRevocation)
	Owner(A, ConnectorLaunch) (ConnectorParticipant, error)
	Route(A, S, ConnectorExecutionCeiling) (*connector.CodexRead, error)
	Start(context.Context, A, connector.Binding) (ConnectorTransport, error)
	AttachRenewal(A)
	Renew(context.Context, A) error
}
