package history

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/id"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

var (
	errAuthorityInvalid     = errors.New("chat_history_authority_invalid")
	errAuthorityUnavailable = errors.New("chat_history_authority_unavailable")
)

// Capability is the Chat history read authority. The inherited Desktop pipe has
// one trusted selected profile owner. This authority authorizes only that
// owner's retained local Chat content in this exact live backend. It is not a
// Computer/workspace lease, provider account approval, disclosure grant, or
// permission to resume a conversation. No wire body can select a different
// owner/profile or reactivate a closed lifetime.
//
// The injected Gate serializes admission, inspection and Close; no concrete
// synchronization belongs to app.
//
// Capability is a handle: every copy shares one state, so closing any copy
// revokes all of them and every lease they issued.
type Capability struct {
	state *state
}
type state struct {
	gate     owner.Gate
	lifetime context.Context
	scope    capabilityport.HistoryReadScope
	qualify  func() error
	closed   bool
}

// New pins scope to the backend lifetime. The qualify callback is the
// adapter's physical qualification of the profile root; New runs it once and
// every admission and inspection runs it again. The gate is dedicated to this
// authority.
func New(lifetime context.Context, scope capabilityport.HistoryReadScope, gate owner.Gate, qualify func() error) (*Capability, error) {
	if lifetime == nil || lifetime.Err() != nil || !id.Valid(scope.ProfileID) || !id.Valid(scope.BackendGeneration) || !id.Valid(scope.OwnerID) || gate == nil || qualify == nil {
		return nil, errAuthorityInvalid
	}
	if err := qualify(); err != nil {
		return nil, err
	}
	return &Capability{state: &state{
		gate:     gate,
		lifetime: lifetime,
		scope:    scope,
		qualify:  qualify,
	}}, nil
}

func (a *state) current(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || a.closed || a.lifetime.Err() != nil {
		return errAuthorityUnavailable
	}
	// Physical qualification is an adapter operation, outside the app's pure
	// inspection callback. The qualified profile owns its own descriptor lock.
	if err := a.qualify(); err != nil {
		return err
	}
	if ctx.Err() != nil || a.lifetime.Err() != nil {
		return errAuthorityUnavailable
	}
	return nil
}

var _ capabilityport.HistoryReadAuthority = (*Capability)(nil)
