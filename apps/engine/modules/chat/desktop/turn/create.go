package turn

import (
	"context"
	"errors"
	"math"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/start"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var (
	errPreviousAccountRefused = errors.New("chat_previous_account_refused")
	errPreviousHandleRefused  = errors.New("chat_previous_handle_refused")
	errAdmissionUnknown       = errors.New("chat_admission_unknown")
)

func (s *Ingress) serveCreate(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatCreate
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatCreate", &in) != nil {
		return envelope.InvalidRequest()
	}
	v, e := s.create(ctx, r.OperationID, in)
	return envelope.ShapedResult("ChatHandle", v, e)
}

// The claim and the whole admission share one critical section.
func (s *Ingress) create(ctx context.Context, operation string, input wire.ChatCreate) (*wire.ChatHandle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.claim(ctx, operation); err != nil {
		return nil, err
	}
	return s.admit(ctx, operation, input, nil)
}

// Caller holds mu. A new conversation mints its task identity here; a follow-up
// inherits its predecessor's and advances only the turn.
func (s *Ingress) admit(ctx context.Context, operation string, input wire.ChatCreate, account *start.Account) (*wire.ChatHandle, error) {
	id, err := envelope.NewID()
	if err != nil {
		return nil, err
	}
	task, err := envelope.NewID()
	if err != nil {
		return nil, err
	}
	turn, err := envelope.NewID()
	if err != nil {
		return nil, err
	}
	// A participant belongs to this admitted task, not to the owner account.
	// Follow below preserves it with TaskID; a new conversation must not collide
	// with another task when Computer records the captured admission.
	participant, err := envelope.NewID()
	if err != nil {
		return nil, err
	}
	binding := conversation.Binding{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.owner, SessionID: input.SessionId, TaskID: task, TaskEpoch: 1, ParticipantID: participant, TurnID: turn, OperationID: operation, TurnGeneration: 1}
	var previous *conversation.Handle
	var owner client.AccountOwner
	var model capability.CapturedModel
	if input.PreviousHandle != nil {
		if account != nil {
			return nil, errPreviousAccountRefused
		}
		old, ok := s.handles[*input.PreviousHandle]
		if !ok || old.Binding.SessionID != input.SessionId || old.Binding.TurnGeneration == math.MaxUint64 {
			return nil, errPreviousHandleRefused
		}
		binding = old.Binding
		binding.TurnID = turn
		binding.OperationID = operation
		binding.TurnGeneration++
		previous = old.Conversation
		owner = old.account
		model = old.model
	}
	in := conversation.Input{Required: conversation.RequiredControls{Model: input.Required.Model, Effort: input.Required.Effort, Mode: input.Required.Mode, Connector: input.Required.Connector}, Binding: binding, Selection: Selection(input.Selection), Resolution: Resolution(input.Resolution), Prompt: input.Prompt}
	var handle *conversation.Handle
	if previous == nil {
		if account == nil {
			handle, err = s.facade.Create(ctx, in)
		} else {
			// The start captures a model before it admits; without one no Send
			// of this conversation would recheck it.
			if account.Model == nil {
				return nil, errAuthorizationInvalid
			}
			authorize, e := authorization(s.consent, &account.Approved, binding, in.Selection.AccountID, account.Model)
			if e != nil {
				return nil, e
			}
			owner = account.Owner
			model = account.Model
			handle, err = s.facade.CreateAuthorized(ctx, in, authorize)
		}
	} else {
		handle, err = s.facade.Follow(ctx, previous, in)
	}
	// A handle returned together with an error may exist: keep it reachable.
	if handle != nil {
		s.handles[id] = Handle{ID: id, Binding: binding, Conversation: handle, account: owner, model: model}
	}
	if err != nil {
		return nil, err
	}
	if handle == nil {
		return nil, errAdmissionUnknown
	}
	out := s.handles[id].Wire()
	return &out, nil
}
