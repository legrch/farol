// Package browser adapts the Chat browser capability to a Root-injected exchange.
package browser

import (
	"context"
	"errors"
	"math"
	"reflect"
	"time"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid   Code = "CHAT_BROWSER_BRIDGE_INVALID"
	Mismatch  Code = "CHAT_BROWSER_BRIDGE_MISMATCH"
	Expired   Code = "CHAT_BROWSER_BRIDGE_EXPIRED"
	Unsettled Code = "CHAT_BROWSER_BRIDGE_UNKNOWN"
)

// Is makes Expired also client.ErrNotHandedOut: call gives it only while no
// Exchange was invoked. What follows an Exchange is Unsettled.
func (c Code) Is(target error) bool {
	return c == Expired && target == clientport.ErrNotHandedOut
}

const MaxPromptBytes = 8192

type Clock interface {
	NowMillis() uint64
}
type Scope struct {
	ProfileID         string
	BackendGeneration string
}

// Client owns only immutable composition. The live Chat owner owns
// one-shot intent/queue/result state; Root/Desktop own physical correlation and
// witness consumption. There is no retry loop, fallback or private scheduler.
type Client struct {
	lifetime context.Context
	scope    Scope
	exchange clientport.Exchange
	clock    Clock
}

var _ clientport.Browser = (*Client)(nil)

func New(ctx context.Context, scope Scope, exchange clientport.Exchange, clock Clock) (*Client, error) {
	if nilCapability(ctx) || ctx.Err() != nil || nilCapability(exchange) || nilCapability(clock) || !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) {
		return nil, Invalid
	}
	return &Client{
		lifetime: ctx,
		scope:    scope,
		exchange: exchange,
		clock:    clock,
	}, nil
}

// call sends once. The remaining budget is relative only for ctx cancellation;
// the command retains the exact absolute UTC deadline for Root/physical checks.
// No goroutine is started to abandon or duplicate an Exchange that ignores ctx.
func (a *Client) call(command browser.Command, deadline uint64) (browser.Reply, error) {
	if a == nil || a.lifetime.Err() != nil {
		return nil, Expired
	}
	now := a.clock.NowMillis()
	if deadline == 0 || deadline <= now {
		return nil, Expired
	}
	remaining := deadline - now
	if remaining > uint64(math.MaxInt64/int64(time.Millisecond)) {
		return nil, Invalid
	}
	ctx, cancel := context.WithTimeout(a.lifetime, time.Duration(remaining)*time.Millisecond)
	defer cancel()
	if ctx.Err() != nil {
		return nil, Expired
	}
	reply, err := a.exchange.Exchange(ctx, command)
	if errors.Is(err, clientport.ErrNotHandedOut) {
		return nil, clientport.ErrNotHandedOut
	}
	if errors.Is(err, clientport.ErrPageGone) {
		return nil, clientport.ErrPageGone
	}
	if err != nil || reply == nil || ctx.Err() != nil || a.lifetime.Err() != nil || a.clock.NowMillis() >= deadline {
		return nil, Unsettled
	}
	return reply, nil
}
func (a *Client) validLease(lease turn.Reservation) bool {
	if a == nil {
		return false
	}
	i := lease.Identity
	for _, id := range []string{i.ProfileID, i.OwnerID, i.SessionID, i.TaskID, i.TurnID, i.OperationID, lease.BackendGeneration} {
		if !opaque.Valid(id) {
			return false
		}
	}
	return i.ProfileID == a.scope.ProfileID && lease.BackendGeneration == a.scope.BackendGeneration && i.Generation > 0 && lease.Ordinal >= 1 && lease.Ordinal <= 5 && lease.Generation > 0
}
func (a *Client) validBinding(b turn.Binding) bool {
	return a.validLease(b.Reservation) && opaque.Valid(b.Document.ViewID) && b.Document.ViewGeneration > 0 && b.Document.DocumentGeneration > 0 && ((b.Document.ProviderState == turn.ProviderHome && b.Document.ConversationID == "") || (b.Document.ProviderState == turn.ProviderBound && opaque.Valid(b.Document.ConversationID)))
}
func validCode(s string) bool {
	if len(s) > 120 {
		return false
	}
	for n, c := range s {
		if c >= 'A' && c <= 'Z' {
			continue
		}
		if n > 0 && ((c >= '0' && c <= '9') || c == '_') {
			continue
		}
		return false
	}
	return true
}
func validPrevious(user, reply string) bool {
	return (user == "" && reply == "") || (opaque.Valid(user) && opaque.Valid(reply))
}

func nilCapability(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Func, reflect.Slice, reflect.Chan:
		return v.IsNil()
	}
	return false
}
