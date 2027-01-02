// Package intent owns the read intents of one root lifetime: the previews Chat
// admitted, the Task and Turn IDs they consumed, each preview's one-shot
// account approval, model selection, promotion and withdrawal, and the guard of
// every Send of a promoted preview. It is their only writer.
//
// Locks. The Service adds no lock of its own. Every operation holds the root's
// effects gate from entry to return, so publication, admission, approval,
// resolution, promotion and withdrawal cannot replace each other's captured
// preview. The root state gate is held only to look a preview up or to
// record consumed IDs, never across a claim, a root operation, Chat or an
// account owner. The check of a Send takes neither gate.
package intent

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

var (
	errInvalid     = errors.New("read_intent_invalid")
	errUnavailable = errors.New("read_intent_unavailable")
	errNotOwned    = errors.New("read_intent_not_owned")
)

// Deps are the Service's ports. Effects and State are the root's own
// gates, Root its publication state and Claim its one claim set. Identity is
// read when used. Clock times the derived grant; Approvals gives the clock of an
// account approval, read when one is made. Issue builds the authority of one
// Send. Route selects the route of one admission; it is called once, before the
// admission commits.
type Deps struct {
	// Effects and State are each one non-recursive lock.
	Effects        gate.Gate
	State          gate.Gate
	Root           capabilityport.IntentRoot
	Claim          func(string) error
	ClaimAdmission func(string) (bool, error)
	Store          repoport.IntentGrants
	Identity       func() authority.PublicationIdentity
	Clock          clock.Clock
	Approvals      func() peerport.IntentClock
	NewID          func() (string, error)
	ValidID        func(string) bool
	Unavailable    func() error
	Issue          func(repoport.AccessRepository, peerport.CurrentTaskAdmission, clock.Clock, authority.Participant, authority.Approval) (capabilityport.IntentIssuer, error)
	Route          func(peerport.CurrentTaskAdmission, authority.Participant, authority.Approval) (capabilityport.IntentRoute, error)
}

// Service is the read intent owner.
type Service struct {
	deps Deps
	// Guarded by Effects. chat admits previews of a Chat composition; shared is
	// the Chat owner that also promotes them and serves their follow-ups, and
	// admits once installed.
	chat   peerport.IntentChat
	shared peerport.IntentChat
	// captured is written under Effects and read under Effects and State.
	captured map[string]*preview
	// Guarded by State.
	tasks map[string]bool
	turns map[string]bool
}

// preview is one admitted owner, retained before Computer IO. Body IDs only
// select it after exact receipt comparison; they never create it.
type preview struct {
	owner   peerport.IntentOwner
	binding intent.Binding
	fence   uint64

	// Installed together inside the admission's commit.
	admission  *intent.Receipt
	issuer     capabilityport.IntentIssuer
	clock      clock.Clock
	access     repoport.AccessRepository
	activation capabilityport.IntentRoot
	seal       seal
	issue      func(repoport.AccessRepository, peerport.CurrentTaskAdmission, clock.Clock, authority.Participant, authority.Approval) (capabilityport.IntentIssuer, error)

	account        peerport.IntentAccount
	accountInput   *Confirmation
	accountReceipt *Approved
	modelInput     [32]byte
	modelCapture   *intent.Capture
	promoteInput   *intent.Promotion
	promoted       *intent.Handle
	withdrawn      bool
}

// seal is the ceiling of the original admission.
type seal struct {
	participant authority.Participant
	approval    authority.Approval
}

// errDependencies reports a Service constructed without a required port.
var errDependencies = errors.New("intent: missing dependency")

// New returns an owner without previews and without a Chat owner: it refuses
// every operation until Attach.
func New(d Deps) (*Service, error) {
	if d.Effects == nil || d.State == nil || d.Root == nil || d.Claim == nil || d.ClaimAdmission == nil || d.Store == nil || d.Identity == nil ||
		d.Clock == nil || d.Approvals == nil || d.NewID == nil || d.ValidID == nil || d.Unavailable == nil || d.Issue == nil || d.Route == nil {
		return nil, errDependencies
	}
	return &Service{
		deps:     d,
		captured: make(map[string]*preview),
		tasks:    make(map[string]bool),
		turns:    make(map[string]bool),
	}, nil
}

// lookup selects the preview of one exact receipt. The caller holds Effects, or
// is a test.
func (s *Service) lookup(receipt intent.Receipt) (*preview, error) {
	s.deps.State.Lock()
	defer s.deps.State.Unlock()
	if s.deps.Root.Unknown() || s.shared == nil {
		return nil, errUnavailable
	}
	c := s.captured[receipt.OperationID]
	if c == nil || c.owner == nil || c.admission == nil || *c.admission != receipt {
		return nil, errNotOwned
	}
	return c, nil
}

// Attach gives the Service its Chat owner at composition, before it serves.
func Attach(s *Service, chat peerport.IntentChat) error {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if chat == nil {
		return s.deps.Unavailable()
	}
	s.chat = chat
	return nil
}

// ChatHost is what composition reads of the Chat host whose turns the read
// intents of a root become.
type ChatHost struct {
	ProfileID         string
	BackendGeneration string
	Owner             string
}

// Share installs the shared Chat owner once, before the first admission:
// promotion and every later follow-up must reach the facade that admitted. It
// refuses a Chat host of another profile, backend or owner than the Computer
// root.
func Share(s *Service, chat peerport.IntentChat, host ChatHost, root authority.PublicationIdentity) error {
	if host.ProfileID != root.ProfileID || host.BackendGeneration != root.BackendGeneration || host.Owner != root.OwnerID {
		return workspace.Unavailable()
	}
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if chat == nil || len(s.captured) != 0 || s.shared != nil {
		return s.deps.Unavailable()
	}
	s.shared = chat
	return nil
}
