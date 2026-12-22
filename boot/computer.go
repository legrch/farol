package boot

import (
	"context"

	chatct "github.com/legrch/farol/modules/chat/contracts/admission"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	filesystem "github.com/legrch/farol/modules/computer/infra/filesystem"
	admissionpeer "github.com/legrch/farol/modules/computer/infra/peer/admission"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	taskct "github.com/legrch/farol/modules/task/contracts/admission"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// ComputerRoute is one selected live execution route of this root.
type ComputerRoute = connectordesktop.Route

// ComputerForChat takes the actual admitted handle's published facade and the
// already qualified native state owner. The immutable seal comes from its
// original admission, never decoded startup metadata or request correlation.
func ComputerForChat(store *accessrepo.Store, current *chatct.Current, seal execution.Ceiling, native *filesystem.Workspace) (*ComputerRoute, error) {
	if store == nil || current == nil || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	peer, err := admissionpeer.NewChat(current)
	if err != nil {
		return nil, connectordesktop.RouteFailure(err)
	}
	return connectordesktop.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// ComputerForTask selects the exact delegated task facade once, independently
// of every desktop request. Boot keeps this route for that owner's lifetime.
func ComputerForTask(store *accessrepo.Store, current *taskct.Contract, seal execution.Ceiling, native *filesystem.Workspace) (*ComputerRoute, error) {
	if store == nil || current == nil || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	peer, err := admissionpeer.NewTask(current)
	if err != nil {
		return nil, connectordesktop.RouteFailure(err)
	}
	return connectordesktop.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// computerRoot builds the root's publication service over the root's lock
// instances. Its claim set is the root's one claim set, gated by the root
// state lock, so a poison and a claim stay one serialized decision. The
// Store, identity and clock are read from the root when used.
func computerRoot(root *ComputerIngress) (*publication.Service, error) {
	return publication.New(publication.Dependencies{Effects: &root.effects, Projection: &root.approvalProjection, Fence: &root.guard.mu, State: &root.mu,
		Claims: root.claimSet, Store: heldStore(root), Codec: connectordesktop.Digest{}, Identity: root.publicationIdentity,
		Clock: root.publicationClock, Timers: systemclock.System{}, NewID: desktop.NewID, Unavailable: workspacect.StoreUnavailable,
		PublicationUnknown: publicationUnknown})
}

// heldStore adapts the Store the root holds when it is used.
func heldStore(root *ComputerIngress) accessrepo.Publication {
	return accessrepo.NewPublication(func() accessrepo.Held { return root.store }, workspacect.StoreUnavailable)
}

// claimSet builds the root's one claim set over the service's state gate.
func (s *ComputerIngress) claimSet(state publication.Gate, revoked func() bool) (publication.Claims, error) {
	var err error
	s.operations, err = operationsvc.New(operationsvc.Dependencies{Gate: state, Revoked: revoked, Valid: desktop.ValidID, Unavailable: workspacect.StoreUnavailable})
	return publication.ClaimFunc(s.claim), err
}

// publicationIdentity is the root identity a publication belongs to.
func (s *ComputerIngress) publicationIdentity() computerport.PublicationIdentity {
	return computerport.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

// held reads the root state under the gates the caller holds (see
// publication.HeldResult).
func (s *ComputerIngress) held(q publication.HeldQuery) publication.HeldResult {
	out, err := s.root.Held(context.Background(), q)
	if err != nil {
		return publication.HeldResult{}
	}
	return *out
}

// unknown reads the root's uncertainty; the caller holds mu.
func (s *ComputerIngress) unknown() bool { return s.held(publication.HeldQuery{State: true}).Unknown }

// retiring reads the root's retirement; the caller holds effects.
func (s *ComputerIngress) retiring() bool {
	return s.held(publication.HeldQuery{Effects: true}).Retiring
}

// snapshot copies the record and the uncertainty under mu.
func (s *ComputerIngress) snapshot() publication.SnapshotResult {
	out, err := s.root.Snapshot(context.Background(), publication.SnapshotQuery{})
	if err != nil {
		return publication.SnapshotResult{}
	}
	return *out
}

// withCurrent runs inspect over the current root state under guard.mu, then
// mu.
func (s *ComputerIngress) withCurrent(inspect func(publication.Current) error) error {
	_, err := s.root.WithCurrent(context.Background(), publication.WithCurrentQuery{Inspect: inspect})
	return err
}

// inactive reports whether fence may start a publication or an admission.
func (s *ComputerIngress) inactive(fence uint64) bool {
	out, err := s.root.Inactive(context.Background(), publication.InactiveQuery{Fence: fence})
	if err != nil {
		return false
	}
	return out.Inactive
}

// active reports whether fence is the active revision.
func (s *ComputerIngress) active(fence uint64) bool {
	out, err := s.root.Active(context.Background(), publication.ActiveQuery{Fence: fence})
	if err != nil {
		return false
	}
	return out.Active
}

// activate activates the exact withdrawn revision fence.
func (s *ComputerIngress) activate(fence uint64) error {
	_, err := s.root.Activate(context.Background(), publication.ActivateCommand{Fence: fence})
	return err
}

// admission binds current to the exact revision fence.
func (s *ComputerIngress) admission(fence uint64, current computerport.CurrentTaskAdmission) computerport.CurrentTaskAdmission {
	out, err := s.root.Admission(context.Background(), publication.AdmissionQuery{Fence: fence, Current: current})
	if err != nil {
		return nil
	}
	return out.Admission
}

// commit installs a known effect at fence, or marks the root unknown when
// the fence crossed it.
func (s *ComputerIngress) commit(fence uint64, activate bool, install func()) error {
	_, err := s.root.Commit(context.Background(), publication.CommitCommand{Fence: fence, Activate: activate, Install: install})
	return err
}

// The claim set records every consumed operation ID for this backend lifetime.
// Nothing is evicted and no count refuses a claim: an ID stays claimed until the
// process exits, so a late or lost reply can never mint replacement work. Each
// entry is a fixed-size digest plus one state byte. A durable operation-ID
// record is deferred; a restart empties the set exactly as before. Connector
// Close, read-intent withdrawal and authority Deactivate claim like any other
// call: with no capacity to reach they need no reserve.
func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: operation})
	return err
}
