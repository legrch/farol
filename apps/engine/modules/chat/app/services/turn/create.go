package turn

import (
	"context"
	"errors"
	"math"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// CreateCommand is one new turn. Previous names the handle it follows; without one
// the turn begins a conversation. The caller has validated the operation ID.
type CreateCommand struct {
	OperationID, SessionID string
	Previous               *string
	Prompt                 string
	Required               selection.RequiredControls
	Selection              selection.Selection
	Resolution             selection.ModelResolution
}

// CreateResult names the admitted turn.
type CreateResult struct {
	Handle  string
	Binding turn.TurnBinding
}

// Create admits one turn. The claim and the whole admission share one critical
// section. After an error the turn may exist.
func (s *Service) Create(ctx context.Context, cmd CreateCommand) (*CreateResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.claim(ctx, cmd.OperationID); err != nil {
		return nil, err
	}
	return s.admit(ctx, cmd, nil)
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
