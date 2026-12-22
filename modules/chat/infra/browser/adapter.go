// Package browser adapts the Chat browser capability to a Root-injected exchange.
package browser

import (
	"context"
	"math"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/modules/chat/app/port"
	browserport "github.com/legrch/farol/modules/chat/app/port/browser"
	kerneldigest "github.com/legrch/farol/pkg/kernel/domain/digest"
	opaque "github.com/legrch/farol/pkg/kernel/domain/id"
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid   Code = "CHAT_BROWSER_BRIDGE_INVALID"
	Mismatch  Code = "CHAT_BROWSER_BRIDGE_MISMATCH"
	Expired   Code = "CHAT_BROWSER_BRIDGE_EXPIRED"
	Unsettled Code = "CHAT_BROWSER_BRIDGE_UNKNOWN"
)
const MaxPromptBytes = 8192

type Clock interface{ NowMillis() uint64 }
type Scope struct{ ProfileID, BackendGeneration string }

// Adapter owns only immutable composition and mapping. The live Chat owner owns
// one-shot intent/queue/result state; Root/Desktop own physical correlation and
// witness consumption. There is no retry loop, fallback or private scheduler.
type Adapter struct {
	lifetime context.Context
	scope    Scope
	exchange browserport.Exchange
	clock    Clock
}

var _ port.VerifiedBrowser = (*Adapter)(nil)

func New(ctx context.Context, scope Scope, exchange browserport.Exchange, clock Clock) (*Adapter, error) {
	if nilCapability(ctx) || ctx.Err() != nil || nilCapability(exchange) || nilCapability(clock) || !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) {
		return nil, Invalid
	}
	return &Adapter{lifetime: ctx, scope: scope, exchange: exchange, clock: clock}, nil
}

// call sends once. The remaining budget is relative only for ctx cancellation;
// the command retains the exact absolute UTC deadline for Root/physical checks.
// No goroutine is started to abandon or duplicate an Exchange that ignores ctx.
func (a *Adapter) call(command browserport.Command, deadline uint64) (browserport.Reply, error) {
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
	if err != nil || reply == nil || ctx.Err() != nil || a.lifetime.Err() != nil || a.clock.NowMillis() >= deadline {
		return nil, Unsettled
	}
	return reply, nil
}
func (a *Adapter) validLease(lease port.BrowserLease) bool {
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
func (a *Adapter) validBinding(b port.BrowserBinding) bool {
	return a.validLease(b.Lease) && opaque.Valid(b.ViewID) && b.ViewGeneration > 0 && b.DocumentGeneration > 0 && ((b.ProviderState == port.ProviderHome && b.ConversationID == "") || (b.ProviderState == port.ProviderBound && opaque.Valid(b.ConversationID)))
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

func (a *Adapter) Prepare(r port.PrepareRequest) (*port.PrepareResponse, error) {
	if !a.validLease(r.Lease) || !r.Target.Valid() {
		return nil, Invalid
	}
	raw, err := a.call(browserport.PrepareCommand{Target: targetFromPort(r.Target), Lease: leaseFromPort(r.Lease), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browserport.PreparedReply)
	if !ok {
		return nil, Unsettled
	}
	b := bindingToPort(reply.Binding)
	if !a.validBinding(b) || b.Lease != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch port.Readiness(reply.Readiness) {
	case port.Ready, port.OwnerRequired, port.SignInRequired, port.Unavailable:
	default:
		return nil, Unsettled
	}
	if r.Target.Mode == port.NewSaved && (reply.Saved || b.ProviderState != port.ProviderHome) {
		return nil, Unsettled
	}
	if (reply.Readiness == string(port.Ready) || reply.Readiness == string(port.OwnerRequired)) && r.Target.Mode == port.OwnedSaved && !reply.Saved {
		return nil, Unsettled
	}
	if r.Target.Mode == port.OwnedSaved && (b.ProviderState != port.ProviderBound || b.ConversationID != r.Target.ConversationID) {
		return nil, Unsettled
	}
	return &port.PrepareResponse{Saved: reply.Saved, Readiness: port.Readiness(reply.Readiness), Binding: b, Code: reply.Code}, nil
}
func (a *Adapter) VerifySend(r port.VerifySendRequest) (*port.SendVerification, error) {
	if !a.validBinding(r.Binding) || !r.Requested.Valid() || !r.Required.Valid(r.Requested) || !kerneldigest.Valid(r.IntentDigest) || !validPrevious(r.PreviousUserTurnID, r.PreviousReplyID) {
		return nil, Invalid
	}
	raw, err := a.call(browserport.VerifySendCommand{Required: requiredFromPort(r.Required), Binding: bindingFromPort(r.Binding), Requested: selectionFromPort(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browserport.VerifiedReply)
	if !ok {
		return nil, Unsettled
	}
	proof := verificationToPort(reply.Verification)
	if !port.ValidVerification(r, &proof) || proof.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Unsettled
	}
	return &proof, nil
}
func (a *Adapter) Send(r port.SendRequest) (*port.SendResponse, error) {
	v := r.Verification
	expected := port.VerifySendRequest{Binding: r.Binding, Requested: v.Pinned, Required: v.Required, PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, IntentDigest: r.IntentDigest}
	if !a.validBinding(r.Binding) || !kerneldigest.Valid(r.IntentDigest) || len(r.Prompt) < 1 || len(r.Prompt) > MaxPromptBytes || !utf8.ValidString(r.Prompt) || !validPrevious(v.PreviousUserTurnID, v.PreviousReplyID) || !port.ValidVerification(expected, &v) || v.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Invalid
	}
	raw, err := a.call(browserport.SendCommand{Binding: bindingFromPort(r.Binding), Verification: verificationFromPort(v), IntentDigest: r.IntentDigest, Prompt: r.Prompt, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browserport.SentReply)
	if !ok || bindingToPort(reply.Binding) != r.Binding || reply.VerificationID != v.EvidenceID || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch port.SendStatus(reply.Status) {
	case port.Submitted, port.NotSent, port.SendUnknown:
	default:
		return nil, Unsettled
	}
	return &port.SendResponse{Binding: r.Binding, VerificationID: reply.VerificationID, Status: port.SendStatus(reply.Status), Code: reply.Code}, nil
}
func (a *Adapter) Observe(r port.ObserveRequest) (*port.ObserveResponse, error) {
	limit := r.Limit
	if limit == 0 {
		limit = port.MaxObserveEvents
	}
	if !a.validBinding(r.Binding) || limit < 1 || limit > port.MaxObserveEvents || r.AfterSequence == math.MaxUint64 {
		return nil, Invalid
	}
	raw, err := a.call(browserport.ObserveCommand{Binding: bindingFromPort(r.Binding), AfterSequence: r.AfterSequence, Limit: limit, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browserport.ObservedReply)
	if !ok || len(reply.Events) > limit {
		return nil, Unsettled
	}
	// Validate semantic byte/ID bounds BEFORE allocating the port event slice.
	bytes := 0
	for _, e := range reply.Events {
		if len(e.Text) > port.MaxObserveTextBytes || !utf8.ValidString(e.Text) || !validCode(e.Code) || (e.ProviderConversationID != "" && !opaque.Valid(e.ProviderConversationID)) || (e.UserTurnID != "" && !opaque.Valid(e.UserTurnID)) || (e.ReplyID != "" && !opaque.Valid(e.ReplyID)) || (e.SegmentID != "" && !opaque.Valid(e.SegmentID)) {
			return nil, Unsettled
		}
		bytes += len(e.ProviderConversationID) + len(e.Text) + len(e.Code) + len(e.UserTurnID) + len(e.ReplyID) + len(e.SegmentID)
		if bytes > port.MaxObservePageBytes {
			return nil, Unsettled
		}
	}
	events := make([]port.BrowserObservation, 0, len(reply.Events))
	for _, e := range reply.Events {
		events = append(events, port.BrowserObservation{ProviderConversationID: e.ProviderConversationID, Binding: bindingToPort(e.Binding), Sequence: e.Sequence, ObservedAtMillis: e.ObservedAtMillis, Kind: port.ObservationKind(e.Kind), Text: e.Text, Code: e.Code, UserTurnID: e.UserTurnID, ReplyID: e.ReplyID, SegmentID: e.SegmentID})
	}
	result := &port.ObserveResponse{Events: events, Gap: reply.Gap}
	if err := port.ValidateObserveResponse(r, result); err != nil {
		return nil, Unsettled
	}
	return result, nil
}
func (a *Adapter) Cancel(r port.CancelRequest) (*port.CancelResponse, error) {
	if !a.validBinding(r.Binding) {
		return nil, Invalid
	}
	raw, err := a.call(browserport.CancelCommand{Binding: bindingFromPort(r.Binding), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browserport.CancelledReply)
	if !ok || bindingToPort(reply.Binding) != r.Binding || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch port.CancelStatus(reply.Status) {
	case port.CancelRequested, port.CancelConfirmed, port.AlreadyTerminal, port.CancelUnknown:
	default:
		return nil, Unsettled
	}
	return &port.CancelResponse{Binding: r.Binding, Status: port.CancelStatus(reply.Status), Code: reply.Code}, nil
}
func (a *Adapter) Dispose(r port.DisposeRequest) (*port.DisposeResponse, error) {
	if !a.validLease(r.Lease) {
		return nil, Invalid
	}
	raw, err := a.call(browserport.DisposeCommand{Lease: leaseFromPort(r.Lease), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browserport.DisposedReply)
	if !ok || leaseToPort(reply.Lease) != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	return &port.DisposeResponse{Lease: r.Lease, Confirmed: reply.Confirmed, Code: reply.Code}, nil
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
