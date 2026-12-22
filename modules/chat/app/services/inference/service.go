// Package inference owns bounded, explicitly selected no-tools plan inference.
// It does not admit Browser turns, grant Computer access or create provider history.
package inference

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	domaininference "github.com/legrch/farol/modules/chat/domain/inference"
	opaque "github.com/legrch/farol/pkg/kernel/domain/id"
)

// Service depends on the owning lifecycle, journal and account capabilities.
// It supplies no persistence, scheduler, OAuth UI, grants or automatic retries.
type Service struct{ options capability.InferenceOptions }

func New(o capability.InferenceOptions) (*Service, error) {
	if o.Clock == nil || o.Deadline == nil || o.Digester == nil || o.Credentials == nil || o.Transport == nil || o.Authority == nil || o.Ledger == nil || o.Publication == nil {
		return nil, domaininference.Invalid
	}
	return &Service{options: o}, nil
}

func (s *Service) currentTime(b domaininference.Binding, last *uint64) bool {
	now := s.options.Clock.NowMillis()
	if now == 0 || now < *last || now >= b.DeadlineMillis {
		return false
	}
	*last = now
	return true
}

func (s *Service) usable(ctx context.Context, b domaininference.Binding, last *uint64) error {
	if ctx == nil || ctx.Err() != nil {
		return domaininference.Cancelled
	}
	if !s.currentTime(b, last) {
		return domaininference.Cancelled
	}
	return s.options.Authority.WithCurrent(ctx, b, func() error { return nil })
}

func validBinding(b domaininference.Binding) bool {
	return opaque.Valid(b.OperationID) && opaque.Valid(b.ProfileID) && opaque.Valid(b.BackendGeneration) && opaque.Valid(b.OwnerID) && opaque.Valid(b.SessionID) && domaininference.ValidSelection(b.Selection) && opaque.Valid(b.Context.CheckpointID) && domaininference.ValidDigest(b.Context.InputHash) && b.Context.TokenLimit > 0 && b.Context.EstimatedTokens <= b.Context.TokenLimit && b.DeadlineMillis > 0
}

func HasInferenceScopes(c domaininference.Credential) bool {
	if len(c.RequestedScopes) > 64 || len(c.GrantedScopes) > 64 {
		return false
	}
	granted := make(map[string]bool)
	requested := make(map[string]bool)
	for _, scope := range c.GrantedScopes {
		if !opaque.Valid(scope) {
			return false
		}
		granted[scope] = true
	}
	for _, scope := range c.RequestedScopes {
		if !opaque.Valid(scope) {
			return false
		}
		requested[scope] = true
	}
	return granted["resource.invoke"] && granted["chatgpt.tokens.use.direct"] && requested["resource.invoke"] && requested["chatgpt.tokens.use.direct"]
}

func safeCredential(c domaininference.Credential, b domaininference.Binding, now uint64) bool {
	if c.Account != b.Selection.Account || c.Generation == 0 || c.ExpiresAtMillis <= now || len(c.AccessToken) == 0 || len(c.AccessToken) > 16<<10 || !HasInferenceScopes(c) {
		return false
	}
	for _, ch := range c.AccessToken {
		if ch <= 32 || ch >= 127 {
			return false
		}
	}
	return true
}

func metadata(o domaininference.Outcome) domaininference.Outcome { o.Text = ""; return o }

func (s *Service) settle(ctx context.Context, b domaininference.Binding, o domaininference.Outcome) domaininference.Outcome {
	if err := s.options.Ledger.Settle(ctx, b, metadata(o)); err != nil {
		return domaininference.Outcome{State: domaininference.Unknown, RemoteState: o.State, ResponseID: o.ResponseID, Code: domaininference.PersistenceUnknown}
	}
	return o
}

// InferCommand is one original operation and its ordered history.
type InferCommand struct {
	Binding domaininference.Binding
	Input   []domaininference.InputItem
}

// InferResult carries every outcome, refused and UNKNOWN included.
type InferResult struct{ Outcome domaininference.Outcome }

// Infer reserves exactly the original operation before any outbound inference.
// Lost reservation, transport or settlement never produces a second request.
// Text is buffered until a successful terminal and final current publication.
// The error is always nil: a failure is an outcome, never a reason to repeat.
func (s *Service) Infer(ctx context.Context, cmd InferCommand) (*InferResult, error) {
	return &InferResult{Outcome: s.infer(ctx, cmd.Binding, cmd.Input)}, nil
}

func (s *Service) infer(ctx context.Context, b domaininference.Binding, input []domaininference.InputItem) domaininference.Outcome {
	if s == nil || !validBinding(b) {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Invalid}
	}
	if ctx == nil {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Cancelled}
	}
	bounded, cancel, err := s.options.Deadline.Limit(ctx, b.DeadlineMillis)
	if err != nil || bounded == nil || cancel == nil {
		if cancel != nil {
			cancel()
		}
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Cancelled}
	}
	defer cancel()
	ctx = bounded
	var last uint64
	r := domaininference.Dispatch{Model: b.Selection.Model, Input: append([]domaininference.InputItem(nil), input...), DeadlineMillis: b.DeadlineMillis}
	if domaininference.ValidateRequest(r) != nil {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Invalid}
	}
	hash, err := domaininference.InputHash(s.options.Digester, r.Input)
	if err != nil || hash != b.Context.InputHash {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Invalid}
	}
	if err := s.usable(ctx, b, &last); err != nil {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Withdrawn}
	}
	preflight := r
	preflight.Input = append([]domaininference.InputItem(nil), r.Input...)
	if s.options.Transport.Preflight(preflight) != nil {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Invalid}
	}
	raw, err := json.Marshal(struct {
		Binding domaininference.Binding
		Request domaininference.Dispatch
	}{b, r})
	if err != nil {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Invalid}
	}
	intent, err := s.options.Digester.Digest(raw)
	if err != nil || !domaininference.ValidDigest(intent) {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Invalid}
	}
	// Validation and digest ports cannot extend the original lifetime or replace
	// its authority. Recheck immediately before the first journal/secret IO.
	if s.usable(ctx, b, &last) != nil {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Withdrawn}
	}
	reserved, err := s.options.Ledger.Reserve(ctx, b, intent)
	if err != nil {
		return domaininference.Outcome{State: domaininference.Unknown, RemoteState: domaininference.NotSent, Code: domaininference.PersistenceUnknown}
	}
	if !reserved {
		return domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.AlreadyReserved}
	}
	if s.usable(ctx, b, &last) != nil {
		return s.settle(ctx, b, domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Withdrawn})
	}
	c, err := s.options.Credentials.Acquire(ctx, b.Selection)
	if err != nil {
		code := domaininference.CredentialUnavailable
		for _, known := range []domaininference.Code{domaininference.CredentialRefreshUnknown, domaininference.ScopeMissing, domaininference.Withdrawn, domaininference.Cancelled} {
			if errors.Is(err, known) {
				code = known
				break
			}
		}
		return s.settle(ctx, b, domaininference.Outcome{State: domaininference.NotSent, Code: code})
	}
	if !HasInferenceScopes(c) {
		return s.settle(ctx, b, domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.ScopeMissing})
	}
	if !s.currentTime(b, &last) || !safeCredential(c, b, last) {
		return s.settle(ctx, b, domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.CredentialUnavailable})
	}
	if s.usable(ctx, b, &last) != nil {
		return s.settle(ctx, b, domaininference.Outcome{State: domaininference.NotSent, Code: domaininference.Withdrawn})
	}
	o := s.options.Transport.Infer(ctx, c, r)
	if !validOutcome(o) {
		o = domaininference.Outcome{State: domaininference.Unknown, Code: "INFERENCE_PROVIDER_PROTOCOL"}
	}
	if o.State != domaininference.Completed {
		o.Text = ""
		return metadata(s.settle(ctx, b, o))
	}
	// Record the original remote completion even when delivery is withdrawn.
	if s.usable(ctx, b, &last) != nil {
		settled := s.settle(ctx, b, metadata(o))
		if settled.State == domaininference.Unknown {
			return settled
		}
		return domaininference.Outcome{State: domaininference.Suppressed, RemoteState: domaininference.Completed, ResponseID: o.ResponseID, Code: domaininference.Withdrawn}
	}
	settled := s.settle(ctx, b, o)
	if settled.State != domaininference.Completed {
		return metadata(settled)
	}
	if s.usable(ctx, b, &last) != nil {
		return domaininference.Outcome{State: domaininference.Suppressed, RemoteState: domaininference.Completed, ResponseID: o.ResponseID, Code: domaininference.Withdrawn}
	}
	publicationEntered := false
	err = s.options.Authority.WithCurrent(ctx, b, func() error {
		if ctx.Err() != nil || !s.currentTime(b, &last) {
			return domaininference.Cancelled
		}
		publicationEntered = true
		return s.options.Publication.Publish(b, o)
	})
	if err != nil {
		if publicationEntered {
			return domaininference.Outcome{State: domaininference.Unknown, RemoteState: domaininference.Completed, ResponseID: o.ResponseID, Code: domaininference.PublicationUnknown}
		}
		return domaininference.Outcome{State: domaininference.Suppressed, RemoteState: domaininference.Completed, ResponseID: o.ResponseID, Code: domaininference.Withdrawn}
	}
	return o
}

func validOutcome(o domaininference.Outcome) bool {
	if o.RemoteState != "" {
		return false
	}
	switch o.State {
	case domaininference.NotSent, domaininference.Unknown, domaininference.Failed:
		return len(o.Text) == 0 && safeOutcomeCode(o.Code) && (o.ResponseID == "" || opaque.Valid(o.ResponseID))
	case domaininference.Completed:
		return opaque.Valid(o.ResponseID) && o.Code == "" && len(o.Text) <= domaininference.MaxOutputBytes && utf8.ValidString(o.Text)
	default:
		return false
	}
}

func safeOutcomeCode(c domaininference.Code) bool {
	switch c {
	case domaininference.Invalid, domaininference.Withdrawn, domaininference.CredentialUnavailable, domaininference.ScopeMissing, domaininference.Cancelled,
		"INFERENCE_HTTP_REJECTED", "INFERENCE_MODEL_DENIED", "INFERENCE_USAGE_LIMITED",
		"INFERENCE_CREDENTIAL_REJECTED", "INFERENCE_TRANSPORT_UNKNOWN", "INFERENCE_STREAM_INVALID",
		"INFERENCE_STREAM_LIMIT", "INFERENCE_STREAM_INCOMPLETE", "INFERENCE_PROVIDER_FAILED", "INFERENCE_PROVIDER_REFUSED":
		return true
	}
	return false
}
