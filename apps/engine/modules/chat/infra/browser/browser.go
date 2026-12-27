// Package browser adapts the Chat browser capability to a Root-injected exchange.
package browser

import (
	"context"
	"errors"
	"math"
	"reflect"
	"time"
	"unicode/utf8"

	kerneldigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid   Code = "CHAT_BROWSER_BRIDGE_INVALID"
	Mismatch  Code = "CHAT_BROWSER_BRIDGE_MISMATCH"
	Expired   Code = "CHAT_BROWSER_BRIDGE_EXPIRED"
	Unsettled Code = "CHAT_BROWSER_BRIDGE_UNKNOWN"
)

// Is makes Expired also client.ErrNotHandedOut: call gives it only while no
// Exchange was invoked. What follows an Exchange is Unsettled.
func (c Code) Is(target error) bool { return c == Expired && target == client.ErrNotHandedOut }

const MaxPromptBytes = 8192

type Clock interface{ NowMillis() uint64 }
type Scope struct{ ProfileID, BackendGeneration string }

// Adapter owns only immutable composition and mapping. The live Chat owner owns
// one-shot intent/queue/result state; Root/Desktop own physical correlation and
// witness consumption. There is no retry loop, fallback or private scheduler.
type Adapter struct {
	lifetime context.Context
	scope    Scope
	exchange client.Exchange
	clock    Clock
}

var _ client.VerifiedBrowser = (*Adapter)(nil)

func New(ctx context.Context, scope Scope, exchange client.Exchange, clock Clock) (*Adapter, error) {
	if nilCapability(ctx) || ctx.Err() != nil || nilCapability(exchange) || nilCapability(clock) || !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) {
		return nil, Invalid
	}
	return &Adapter{lifetime: ctx, scope: scope, exchange: exchange, clock: clock}, nil
}

// call sends once. The remaining budget is relative only for ctx cancellation;
// the command retains the exact absolute UTC deadline for Root/physical checks.
// No goroutine is started to abandon or duplicate an Exchange that ignores ctx.
func (a *Adapter) call(command bridge.Command, deadline uint64) (bridge.Reply, error) {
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
	if errors.Is(err, client.ErrNotHandedOut) {
		return nil, client.ErrNotHandedOut
	}
	if errors.Is(err, client.ErrPageGone) {
		return nil, client.ErrPageGone
	}
	if err != nil || reply == nil || ctx.Err() != nil || a.lifetime.Err() != nil || a.clock.NowMillis() >= deadline {
		return nil, Unsettled
	}
	return reply, nil
}
func (a *Adapter) validLease(lease browser.Lease) bool {
	if a == nil {
		return false
	}
	i := lease.Identity
	for _, id := range []string{i.ProfileID, i.OwnerID, i.SessionID, i.TaskID, i.TurnID, i.OperationID, lease.BackendGeneration} {
		if !opaque.Valid(id) {
			return false
		}
	}
	return i.ProfileID == a.scope.ProfileID && lease.BackendGeneration == a.scope.BackendGeneration && i.TurnGeneration > 0 && lease.SlotOrdinal >= 1 && lease.SlotOrdinal <= 5 && lease.SlotGeneration > 0
}
func (a *Adapter) validBinding(b browser.Binding) bool {
	return a.validLease(b.Lease) && opaque.Valid(b.ViewID) && b.ViewGeneration > 0 && b.DocumentGeneration > 0 && ((b.ProviderState == browser.ProviderHome && b.ConversationID == "") || (b.ProviderState == browser.ProviderBound && opaque.Valid(b.ConversationID)))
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

func (a *Adapter) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	if !a.validLease(r.Lease) || !r.Target.Valid() {
		return nil, Invalid
	}
	raw, err := a.call(bridge.PrepareCommand{Target: targetFromPort(r.Target), Lease: leaseFromPort(r.Lease), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.PreparedReply)
	if !ok {
		return nil, Unsettled
	}
	b := bindingToPort(reply.Binding)
	if !a.validBinding(b) || b.Lease != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch client.Readiness(reply.Readiness) {
	case client.Ready, client.OwnerRequired, client.SignInRequired, client.Unavailable:
	default:
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.NewSaved && (reply.Saved || b.ProviderState != browser.ProviderHome) {
		return nil, Unsettled
	}
	if (reply.Readiness == string(client.Ready) || reply.Readiness == string(client.OwnerRequired)) && r.Target.Mode == conversation.OwnedSaved && !reply.Saved {
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.OwnedSaved && (b.ProviderState != browser.ProviderBound || b.ConversationID != r.Target.ConversationID) {
		return nil, Unsettled
	}
	return &client.PrepareResponse{Saved: reply.Saved, Readiness: client.Readiness(reply.Readiness), Binding: b, Code: reply.Code}, nil
}
func (a *Adapter) VerifySend(r browser.VerifySendRequest) (*browser.SendVerification, error) {
	if !a.validBinding(r.Binding) || !r.Requested.Valid() || !r.Required.Valid(r.Requested) || !kerneldigest.Valid(r.IntentDigest) || !validPrevious(r.PreviousUserTurnID, r.PreviousReplyID) {
		return nil, Invalid
	}
	raw, err := a.call(bridge.VerifySendCommand{Required: requiredFromPort(r.Required), Binding: bindingFromPort(r.Binding), Requested: selectionFromPort(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.VerifiedReply)
	if !ok {
		return nil, Unsettled
	}
	proof := verificationToPort(reply.Verification)
	if !browser.ValidVerification(r, &proof) || proof.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Unsettled
	}
	return &proof, nil
}
func (a *Adapter) Send(r client.SendRequest) (*client.SendResponse, error) {
	v := r.Verification
	expected := browser.VerifySendRequest{Binding: r.Binding, Requested: v.Pinned, Required: v.Required, PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, IntentDigest: r.IntentDigest}
	if !a.validBinding(r.Binding) || !kerneldigest.Valid(r.IntentDigest) || len(r.Prompt) < 1 || len(r.Prompt) > MaxPromptBytes || !utf8.ValidString(r.Prompt) || !validPrevious(v.PreviousUserTurnID, v.PreviousReplyID) || !browser.ValidVerification(expected, &v) || v.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Invalid
	}
	raw, err := a.call(bridge.SendCommand{Binding: bindingFromPort(r.Binding), Verification: verificationFromPort(v), IntentDigest: r.IntentDigest, Prompt: r.Prompt, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.SentReply)
	if !ok || bindingToPort(reply.Binding) != r.Binding || reply.VerificationID != v.EvidenceID || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch client.SendStatus(reply.Status) {
	case client.Submitted, client.NotSent, client.SendUnknown:
	default:
		return nil, Unsettled
	}
	return &client.SendResponse{Binding: r.Binding, VerificationID: reply.VerificationID, Status: client.SendStatus(reply.Status), Code: reply.Code}, nil
}
func (a *Adapter) Observe(r browser.ObserveRequest) (*browser.ObserveResponse, error) {
	limit := r.Limit
	if limit == 0 {
		limit = browser.MaxObserveEvents
	}
	if !a.validBinding(r.Binding) || limit < 1 || limit > browser.MaxObserveEvents || r.AfterSequence == math.MaxUint64 {
		return nil, Invalid
	}
	raw, err := a.call(bridge.ObserveCommand{Binding: bindingFromPort(r.Binding), AfterSequence: r.AfterSequence, Limit: limit, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.ObservedReply)
	if !ok || len(reply.Events) > limit {
		return nil, Unsettled
	}
	// Validate semantic byte/ID bounds BEFORE allocating the port event slice.
	bytes := 0
	for _, e := range reply.Events {
		if len(e.Text) > browser.MaxObserveTextBytes || !utf8.ValidString(e.Text) || !validCode(e.Code) || (e.ProviderConversationID != "" && !opaque.Valid(e.ProviderConversationID)) || (e.UserTurnID != "" && !opaque.Valid(e.UserTurnID)) || (e.ReplyID != "" && !opaque.Valid(e.ReplyID)) || (e.SegmentID != "" && !opaque.Valid(e.SegmentID)) {
			return nil, Unsettled
		}
		bytes += len(e.ProviderConversationID) + len(e.Text) + len(e.Code) + len(e.UserTurnID) + len(e.ReplyID) + len(e.SegmentID)
		if bytes > browser.MaxObservePageBytes {
			return nil, Unsettled
		}
	}
	events := make([]browser.Observation, 0, len(reply.Events))
	for _, e := range reply.Events {
		events = append(events, browser.Observation{ProviderConversationID: e.ProviderConversationID, Binding: bindingToPort(e.Binding), Sequence: e.Sequence, ObservedAtMillis: e.ObservedAtMillis, Kind: browser.ObservationKind(e.Kind), Text: e.Text, Code: e.Code, UserTurnID: e.UserTurnID, ReplyID: e.ReplyID, SegmentID: e.SegmentID})
	}
	result := &browser.ObserveResponse{Events: events, Gap: reply.Gap}
	if err := browser.ValidateObserveResponse(r, result); err != nil {
		return nil, Unsettled
	}
	return result, nil
}
func (a *Adapter) Cancel(r client.CancelRequest) (*client.CancelResponse, error) {
	if !a.validBinding(r.Binding) {
		return nil, Invalid
	}
	raw, err := a.call(bridge.CancelCommand{Binding: bindingFromPort(r.Binding), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.CancelledReply)
	if !ok || bindingToPort(reply.Binding) != r.Binding || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch client.CancelStatus(reply.Status) {
	case client.CancelRequested, client.CancelConfirmed, client.AlreadyTerminal, client.CancelUnknown:
	default:
		return nil, Unsettled
	}
	return &client.CancelResponse{Binding: r.Binding, Status: client.CancelStatus(reply.Status), Code: reply.Code}, nil
}
func (a *Adapter) Dispose(r client.DisposeRequest) (*client.DisposeResponse, error) {
	if !a.validLease(r.Lease) {
		return nil, Invalid
	}
	raw, err := a.call(bridge.DisposeCommand{Lease: leaseFromPort(r.Lease), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.DisposedReply)
	if !ok || leaseToPort(reply.Lease) != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	return &client.DisposeResponse{Lease: r.Lease, Confirmed: reply.Confirmed, Code: reply.Code}, nil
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
