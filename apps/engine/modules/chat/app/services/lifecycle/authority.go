package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// CreateConversationAuthorizedCommand is a first turn and the final disclosure
// guard of its one send.
type CreateConversationAuthorizedCommand struct {
	Input         capability.ConversationInput
	Authorization capability.SendAuthorization
}

// CreateConversationAuthorizedResult accompanies an error too: a turn that was
// admitted but not queued stays owned by its caller.
type CreateConversationAuthorizedResult struct{ Conversation *Conversation }

// CreateConversationAuthorized captures the final disclosure guard before the
// same create/admit engine publishes this turn. Exact replay keeps that guard.
func (s *Service) CreateConversationAuthorized(ctx context.Context, cmd CreateConversationAuthorizedCommand) (*CreateConversationAuthorizedResult, error) {
	input, authorization := cmd.Input, cmd.Authorization
	if authorization == nil {
		return nil, Invalid
	}
	c, err := s.createConversation(ctx, input, conversation.Target{Mode: conversation.NewSaved, Required: input.Required, Selection: input.Selection, Resolution: input.Resolution}, nil, authorization)
	if c == nil {
		return nil, err
	}
	return &CreateConversationAuthorizedResult{Conversation: c}, err
}

// This private capability refers to the original live mutation, never replayed
// journal data. Only final send authorization can create it. Ordinary Handle
// projections remain pending/unavailable throughout this interval.
type sendCurrent struct {
	owner      *Service
	mutation   *mutation
	revision   uint64
	active     bool
	request    client.SendRequest
	authorized *client.SendRequest
}

func (c *sendCurrent) WithCurrent(ctx context.Context, inspect func(turn.TurnBinding) error) error {
	if c == nil || c.owner == nil {
		return Invalid
	}
	s := c.owner
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	c.authorized = nil
	if ctx == nil || inspect == nil {
		return Invalid
	}
	if err := c.check(ctx); err != nil {
		return err
	}
	m := c.mutation
	if err := inspect(m.handle.fixed); err != nil {
		return err
	}
	if err := s.current(ctx, m); err != nil {
		return err
	}
	// Select the exact outgoing immutable bytes under both Computer and Chat
	// guards. No further journal commit or verification round trip precedes
	// dispatch; the physical adapter still rechecks its own one-effect witness.
	copy := c.request
	c.authorized = &copy
	return nil
}

// check requires the owner's Gate. Both read-only evidence and final selection
// refer to the same original immutable dispatch; a snapshot never mints authority.
func (c *sendCurrent) check(ctx context.Context) error {
	if !c.active {
		return Unavailable
	}
	s, m := c.owner, c.mutation
	if err := s.current(ctx, m); err != nil {
		return err
	}
	if s.frozen {
		return Frozen
	}
	if s.revision != c.revision || m.entry.Kind != "dispatch" || m.entry.Effect != "send" || m.handle.closed || m.handle.verification != c.request.Verification || browserBinding(m.entry.After.Binding) != c.request.Binding || m.handle.digest != c.request.IntentDigest {
		return Mismatch
	}
	return nil
}
func (c *sendCurrent) AccountSnapshot(ctx context.Context) (approval.AccountObservation, error) {
	if c == nil || c.owner == nil {
		return approval.AccountObservation{}, Invalid
	}
	c.owner.deps.Gate.Lock()
	defer c.owner.deps.Gate.Unlock()
	if ctx == nil {
		c.authorized = nil
		return approval.AccountObservation{}, Invalid
	}
	if err := c.check(ctx); err != nil {
		c.authorized = nil
		return approval.AccountObservation{}, err
	}
	return c.request.Verification.Account, nil
}

func (s *Service) authorizeSend(ctx context.Context, m *mutation, request client.SendRequest) (*client.SendRequest, error) {
	s.deps.Gate.Lock()
	if err := s.current(ctx, m); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	// Verification and the consumer's authorization can both yield. A durable
	// dispatch intent does not grant a new physical Send after admissions freeze.
	// Refuse through the existing known-not-sent settlement path, which must stay
	// available for the original mutation even though new effects are frozen.
	if s.frozen {
		s.deps.Gate.Unlock()
		return nil, Frozen
	}
	authorizer := m.handle.sendAuthorization
	if authorizer == nil {
		s.deps.Gate.Unlock()
		return &request, nil
	}
	current := &sendCurrent{owner: s, mutation: m, revision: s.revision, active: true, request: request}
	s.deps.Gate.Unlock()
	err := authorizer(ctx, current)
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	current.active = false
	if err != nil {
		return nil, err
	}
	if err := s.current(ctx, m); err != nil {
		return nil, err
	}
	if s.frozen {
		return nil, Frozen
	}
	if current.authorized == nil {
		return nil, Unavailable
	}
	return current.authorized, nil
}
