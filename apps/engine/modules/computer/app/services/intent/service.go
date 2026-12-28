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
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

var (
	errInvalid     = errors.New("read_intent_invalid")
	errUnavailable = errors.New("read_intent_unavailable")
	errNotOwned    = errors.New("read_intent_not_owned")
)

// Gate is one non-recursive lock.
type Gate interface {
	Lock()
	Unlock()
}

// Dependencies are the Service's ports. Effects and State are the root's own
// gates, Root its publication state and Claim its one claim set. Identity is
// read when used. Clock times the derived grant and Approvals the account
// approvals. Issue builds the authority of one Send. Route selects the route of
// one admission; it is called once, before the admission commits.
type Dependencies struct {
	Effects, State Gate
	Root           capability.IntentRoot
	Claim          func(string) error
	Store          repo.IntentStore
	Identity       func() authority.PublicationIdentity
	Clock          port.Clock
	Approvals      peer.IntentClock
	NewID          func() (string, error)
	ValidID        func(string) bool
	Unavailable    func() error
	Issue          func(repo.AccessRepository, peer.CurrentTaskAdmission, port.Clock, authority.Participant, authority.Approval) (capability.IntentIssuer, error)
	Route          func(peer.CurrentTaskAdmission, authority.Participant, authority.Approval) (capability.IntentRoute, error)
}

// Service is the read intent owner.
type Service struct {
	deps Dependencies
	// Guarded by Effects. chat admits previews of a Chat composition; shared is
	// the Chat owner that also promotes them and serves their follow-ups, and
	// admits once installed.
	chat      peer.IntentChat
	shared    peer.IntentChat
	approvals peer.IntentClock
	// captured is written under Effects and read under Effects and State.
	captured map[string]*preview
	// Guarded by State.
	tasks, turns map[string]bool
}

// preview is one admitted owner, retained before Computer IO. Body IDs only
// select it after exact receipt comparison; they never create it.
type preview struct {
	owner   peer.IntentOwner
	binding intent.Binding
	fence   uint64

	// Installed together inside the admission's commit.
	admission  *intent.Receipt
	issuer     capability.IntentIssuer
	clock      port.Clock
	access     repo.AccessRepository
	activation capability.IntentRoot
	seal       seal
	issue      func(repo.AccessRepository, peer.CurrentTaskAdmission, port.Clock, authority.Participant, authority.Approval) (capability.IntentIssuer, error)

	account        peer.IntentAccount
	accountInput   *Approval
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

// ErrDependencies reports a Service constructed without a required port.
var ErrDependencies = errors.New("intent: missing dependency")

// New returns an owner without previews and without a Chat owner: it refuses
// every operation until Attach.
func New(d Dependencies) (*Service, error) {
	if d.Effects == nil || d.State == nil || d.Root == nil || d.Claim == nil || d.Store == nil || d.Identity == nil ||
		d.Clock == nil || d.Approvals == nil || d.NewID == nil || d.ValidID == nil || d.Unavailable == nil || d.Issue == nil || d.Route == nil {
		return nil, ErrDependencies
	}
	return &Service{deps: d, approvals: d.Approvals, captured: make(map[string]*preview), tasks: make(map[string]bool), turns: make(map[string]bool)}, nil
}

// AttachCommand names the Chat owner that admits previews.
type AttachCommand struct{ Chat peer.IntentChat }

// AttachResult reports the attachment.
type AttachResult struct{}

// Attach gives the Service its Chat owner at composition, before it serves.
func (s *Service) Attach(_ context.Context, cmd AttachCommand) (*AttachResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if cmd.Chat == nil {
		return nil, s.deps.Unavailable()
	}
	s.chat = cmd.Chat
	return &AttachResult{}, nil
}

// ShareCommand names the Chat owner shared with the rest of Chat.
type ShareCommand struct{ Chat peer.IntentChat }

// ShareResult reports the installation.
type ShareResult struct{}

// Share installs the shared Chat owner once, before the first admission:
// promotion and every later follow-up must reach the facade that admitted.
func (s *Service) Share(_ context.Context, cmd ShareCommand) (*ShareResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if cmd.Chat == nil || len(s.captured) != 0 || s.shared != nil {
		return nil, s.deps.Unavailable()
	}
	s.shared = cmd.Chat
	return &ShareResult{}, nil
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
