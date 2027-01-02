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
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// errDependencies refuses a capability without one of its dependencies.
var errDependencies = errors.New("the live turns capability needs all its dependencies")

// Consent captures the model of an approved start and binds the guard of its
// conversation. Both are asked of one consent, which binds only its own captures.
type Consent interface {
	capabilityport.ModelConsent
	capabilityport.ConversationConsent
}

// Deps are chosen by composition; all are required.
type Deps struct {
	Conversations capabilityport.Conversations
	// The facts every admitted turn is bound to. Composition has validated them.
	ProfileID         string
	BackendGeneration string
	OwnerID           string

	Resolver capabilityport.ModelResolver
	Owners   capabilityport.AccountOwners
	Consent  Consent
	// Clock is the account clock of every start and of every page step.
	Clock clientport.AccountClock
	// NewID mints handles, tasks, turns, participants and approvals.
	NewID func() (string, error)
	// Gate guards the registry and the spent operations. An admission holds it
	// from its claim to its entry; no step of a turn that is there does.
	Gate owner.Gate
	// Pages guards the sends; it is never held over a page step, and never
	// together with Gate.
	Pages owner.Gate
}

// Capability holds live conversations only and drives them to their Send and their
// end: no queue, output, retry policy, provider state or restored admission.
type Capability struct {
	parts   Deps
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
func New(parts Deps) (*Capability, error) {
	if parts.Conversations == nil || parts.ProfileID == "" || parts.BackendGeneration == "" || parts.OwnerID == "" ||
		parts.Resolver == nil || parts.Owners == nil || parts.Consent == nil || parts.Clock == nil || parts.NewID == nil || parts.Gate == nil || parts.Pages == nil {
		return nil, errDependencies
	}
	return &Capability{
		parts:    parts,
		entries:  make(map[string]*entry),
		used:     fence.New(),
		attempts: make(map[string]error),
		reserved: make(map[string]bool),
	}, nil
}

var _ capabilityport.Turns = (*Capability)(nil)

// errAuthorizationInvalid refuses an approved admission that is malformed or that
// would leave a Send unchecked.
var errAuthorizationInvalid = errors.New("chat_account_authorization_invalid")

// approved is what an approved start carries into its admission.
type approved struct {
	account capabilityport.ApprovedAccount
	model   capabilityport.CapturedModel
}

// guard is the check of every Send of one approved conversation. Without a
// captured model no Send would recheck it, and without a guard none would be
// checked at all, so neither admits anything.
func guard(consent capabilityport.ConversationConsent, account approved, original turn.TurnBinding, selected string) (capabilityport.SendAuthorization, error) {
	if account.model == nil || !original.Valid() {
		return nil, errAuthorizationInvalid
	}
	bound, err := consent.Bind(capabilityport.BindParams{
		Account:  &account.account,
		Original: original,
		Selected: selected,
		Model:    account.model,
	})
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
	live       capabilityport.LiveConversation
	beforeSend func(context.Context) error
	model      capabilityport.CapturedModel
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
func (c *Capability) find(handle string) (*entry, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	held, ok := c.entries[handle]
	if !ok {
		return nil, capabilityport.ErrHandleRefused
	}
	return held, nil
}

// claim spends the operation; the caller holds the gate. One ledger covers every
// kind of admission: a late or lost result cannot mint replacement work. An ID
// stays spent for the whole backend lifetime and no count ever refuses it.
func (c *Capability) claim(ctx context.Context, operation string) error {
	if ctx == nil || ctx.Err() != nil || c.used.Claim(operation) != nil {
		return capabilityport.ErrOperationRefused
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
func (c *Capability) admit(ctx context.Context, asked capabilityport.NewTurn, account *approved) (string, turn.TurnBinding, error) {
	// A participant belongs to the admitted task, not to the owner account. A
	// follow-up keeps it with the task; a new conversation must not collide with
	// another task when Computer records the captured admission.
	var handle, task, turnID, participant string
	for _, id := range []*string{&handle, &task, &turnID, &participant} {
		var err error
		if *id, err = c.parts.NewID(); err != nil {
			return "", turn.TurnBinding{}, err
		}
	}
	if _, exists := c.entries[handle]; exists {
		return "", turn.TurnBinding{}, capabilityport.ErrHandleRefused
	}
	next := entry{binding: turn.TurnBinding{
		ProfileID:         c.parts.ProfileID,
		BackendGeneration: c.parts.BackendGeneration,
		OwnerID:           c.parts.OwnerID,
		SessionID:         asked.SessionID,
		TaskID:            task,
		TaskEpoch:         1,
		ParticipantID:     participant,
		TurnID:            turnID,
		OperationID:       asked.OperationID,
		TurnGeneration:    1,
	}}
	var previous capabilityport.LiveConversation
	if asked.Previous != nil {
		if account != nil {
			return "", turn.TurnBinding{}, errPreviousAccountRefused
		}
		old, ok := c.entries[*asked.Previous]
		if !ok || old.binding.SessionID != asked.SessionID || old.binding.TurnGeneration == math.MaxUint64 {
			return "", turn.TurnBinding{}, errPreviousHandleRefused
		}
		next.binding = old.binding
		next.binding.TurnID = turnID
		next.binding.OperationID = asked.OperationID
		next.binding.TurnGeneration++
		next.model = old.model
		previous = old.live
	}
	input := conversation.Input{
		Required:   asked.Required,
		Binding:    next.binding,
		Selection:  asked.Selection,
		Resolution: asked.Resolution,
		Prompt:     asked.Prompt,
	}
	var err error
	switch {
	case previous != nil:
		next.live, err = c.parts.Conversations.Follow(ctx, capabilityport.FollowParams{
			Previous: previous,
			Input:    input,
		})
	case account == nil:
		next.live, err = c.parts.Conversations.Create(ctx, input)
	default:
		var authorize capabilityport.SendAuthorization
		if authorize, err = guard(c.parts.Consent, *account, next.binding, asked.Selection.AccountID); err != nil {
			return "", turn.TurnBinding{}, err
		}
		next.model = account.model
		next.live, err = c.parts.Conversations.CreateAuthorized(ctx, capabilityport.CreateAuthorizedParams{
			Input:         input,
			Authorization: authorize,
		})
	}
	// A conversation returned together with an error may exist: keep it reachable.
	if next.live != nil {
		c.entries[handle] = &next
	}
	if err != nil {
		return "", turn.TurnBinding{}, err
	}
	if next.live == nil {
		return "", turn.TurnBinding{}, errAdmissionUnknown
	}
	return handle, next.binding, nil
}
