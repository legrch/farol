// Package turn owns the live turns of one Chat owner: their one registry, the
// operations that were spent, the identity of every new turn, the order of a
// consented start, and what the next page step of a turn is. A queued turn gets
// its page and is sent once: a turn whose Send was asked for is never sent again,
// whatever came of it, and a turn that found no free page stays queued for a later
// call.
package turn

import (
	"context"
	"errors"
	"math"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// errDependencies refuses a service without one of its dependencies.
var errDependencies = errors.New("the turn service needs all its dependencies")

var (
	// ErrHandleRefused: no turn is retained under that handle.
	ErrHandleRefused = errors.New("chat_handle_refused")
	// ErrOperationRefused: the operation was spent before, or its caller had left.
	ErrOperationRefused = errors.New("chat_ingress_refused")
)

// Consent captures the model of an approved start and binds the guard of its
// conversation. Both are asked of one consent, which binds only its own captures.
type Consent interface {
	capability.ModelConsent
	capability.ConversationConsent
}

// Dependencies are chosen by composition; all are required.
type Dependencies struct {
	Conversations capability.Conversations
	// The facts every admitted turn is bound to. Composition has validated them.
	ProfileID, BackendGeneration, OwnerID string

	Resolver client.ModelResolver
	Owners   client.AccountOwners
	Consent  Consent
	// Clock is the account clock of every start and of every page step.
	Clock client.AccountClock
	// NewID mints handles, tasks, turns, participants and approvals.
	NewID func() (string, error)
	// Gate guards the registry and the spent operations. An admission holds it
	// from its claim to its entry; no step of a turn that is there does.
	Gate domainowner.Gate
	// Pages guards the sends; it is never held over a page step, and never
	// together with Gate.
	Pages domainowner.Gate
}

// Service holds live conversations only and drives them to their Send and their
// end: no queue, output, retry policy, provider state or restored admission.
type Service struct {
	parts   Dependencies
	entries map[string]*entry
	// used holds every operation ID claimed in this backend lifetime. Nothing is
	// evicted and no count bounds it.
	used *fence.Fence
	// busy: a page step is under way.
	busy bool
	// sending is the turn whose Send is under way, empty for none.
	sending string
	// attempts holds every turn that was given to its Send, and what came of it.
	attempts map[string]error
	// reserved holds the turns that have a page and were not sent. Only the step
	// under way touches it.
	reserved map[string]bool
}

// New is inert: it calls no dependency.
func New(parts Dependencies) (*Service, error) {
	if parts.Conversations == nil || parts.ProfileID == "" || parts.BackendGeneration == "" || parts.OwnerID == "" ||
		parts.Resolver == nil || parts.Owners == nil || parts.Consent == nil || parts.Clock == nil || parts.NewID == nil || parts.Gate == nil || parts.Pages == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts, entries: make(map[string]*entry), used: fence.New(), attempts: make(map[string]error), reserved: make(map[string]bool)}, nil
}

// errAuthorizationInvalid refuses an approved admission that is malformed or that
// would leave a Send unchecked.
var errAuthorizationInvalid = errors.New("chat_account_authorization_invalid")

// approved is what an approved start carries into its admission.
type approved struct {
	account client.ApprovedAccount
	model   capability.CapturedModel
}

// guard is the check of every Send of one approved conversation. Without a
// captured model no Send would recheck it, and without a guard none would be
// checked at all, so neither admits anything.
func guard(consent capability.ConversationConsent, account approved, original turn.TurnBinding, selected string) (capability.SendAuthorization, error) {
	if account.model == nil || !original.Valid() {
		return nil, errAuthorizationInvalid
	}
	bound, err := consent.Bind(capability.BindConversationCommand{Account: &account.account, Original: original, Selected: selected, Model: account.model})
	if err != nil {
		return nil, err
	}
	if bound == nil {
		return nil, errAuthorizationInvalid
	}
	return bound.Authorize, nil
}

// entry is one retained turn: its conversation, the identity it was admitted with
// and what a successor inherits from it.
type entry struct {
	binding    turn.TurnBinding
	live       capability.LiveConversation
	beforeSend func(context.Context) error
	model      capability.CapturedModel
	phase      sendPhase
}

type sendPhase uint8

const (
	idle sendPhase = iota
	checking
	sending
)

// find returns the immutable conversation and binding. Only the gate may
// read or change the send phase.
func (s *Service) find(handle string) (*entry, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	held, ok := s.entries[handle]
	if !ok {
		return nil, ErrHandleRefused
	}
	return held, nil
}

// claim spends the operation; the caller holds the gate. One ledger covers every
// kind of admission: a late or lost result cannot mint replacement work. An ID
// stays spent for the whole backend lifetime and no count ever refuses it.
func (s *Service) claim(ctx context.Context, operation string) error {
	if ctx == nil || ctx.Err() != nil || s.used.Claim(operation) != nil {
		return ErrOperationRefused
	}
	return nil
}

var (
	errPreviousAccountRefused = errors.New("chat_previous_account_refused")
	errPreviousHandleRefused  = errors.New("chat_previous_handle_refused")
	errAdmissionUnknown       = errors.New("chat_admission_unknown")
)

// admit runs under the caller's gate and claim. A new conversation mints its task
// identity here; a follow-up inherits its predecessor's and advances only the
// turn.
func (s *Service) admit(ctx context.Context, cmd CreateCommand, account *approved) (*CreateResult, error) {
	// A participant belongs to the admitted task, not to the owner account. A
	// follow-up keeps it with the task; a new conversation must not collide with
	// another task when Computer records the captured admission.
	var handle, task, turnID, participant string
	for _, id := range []*string{&handle, &task, &turnID, &participant} {
		var err error
		if *id, err = s.parts.NewID(); err != nil {
			return nil, err
		}
	}
	if _, exists := s.entries[handle]; exists {
		return nil, ErrHandleRefused
	}
	next := entry{binding: turn.TurnBinding{ProfileID: s.parts.ProfileID, BackendGeneration: s.parts.BackendGeneration, OwnerID: s.parts.OwnerID, SessionID: cmd.SessionID, TaskID: task, TaskEpoch: 1, ParticipantID: participant, TurnID: turnID, OperationID: cmd.OperationID, TurnGeneration: 1}}
	var previous capability.LiveConversation
	if cmd.Previous != nil {
		if account != nil {
			return nil, errPreviousAccountRefused
		}
		old, ok := s.entries[*cmd.Previous]
		if !ok || old.binding.SessionID != cmd.SessionID || old.binding.TurnGeneration == math.MaxUint64 {
			return nil, errPreviousHandleRefused
		}
		next.binding = old.binding
		next.binding.TurnID = turnID
		next.binding.OperationID = cmd.OperationID
		next.binding.TurnGeneration++
		next.model = old.model
		previous = old.live
	}
	input := domainconversation.Input{Required: cmd.Required, Binding: next.binding, Selection: cmd.Selection, Resolution: cmd.Resolution, Prompt: cmd.Prompt}
	var err error
	switch {
	case previous != nil:
		next.live, err = s.parts.Conversations.Follow(ctx, previous, input)
	case account == nil:
		next.live, err = s.parts.Conversations.Create(ctx, input)
	default:
		var authorize capability.SendAuthorization
		if authorize, err = guard(s.parts.Consent, *account, next.binding, cmd.Selection.AccountID); err != nil {
			return nil, err
		}
		next.model = account.model
		next.live, err = s.parts.Conversations.CreateAuthorized(ctx, input, authorize)
	}
	// A conversation returned together with an error may exist: keep it reachable.
	if next.live != nil {
		s.entries[handle] = &next
	}
	if err != nil {
		return nil, err
	}
	if next.live == nil {
		return nil, errAdmissionUnknown
	}
	return &CreateResult{Handle: handle, Binding: next.binding}, nil
}
