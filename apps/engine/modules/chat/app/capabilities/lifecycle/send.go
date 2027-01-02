package lifecycle

import (
	"context"
	"errors"
	"unicode/utf8"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func (c *liveConversation) Send(ctx context.Context, deadline uint64) error {
	return known(busy(c.send(ctx, deadline)), domain.ErrLifecycleUnavailable, clientport.ErrNotHandedOut)
}

func (c *liveConversation) send(ctx context.Context, deadline uint64) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil {
		return domain.ErrLifecycleInvalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if !c.member() {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleMismatch
	}
	if h.observing {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleBusy
	}
	prompt := h.prompt
	if prompt == "" {
		s.deps.Gate.Unlock()
		return domain.ErrTurnTransition
	}
	h.observing = true
	s.deps.Gate.Unlock()
	defer func() { s.deps.Gate.Lock(); h.observing = false; s.deps.Gate.Unlock() }()
	sent, err := h.send(context.WithValue(ctx, observationKey{}, h), prompt, deadline, h.fixed.OperationID)
	if err != nil {
		return err
	}
	view := sent.Turn
	if view.HasResult {
		s.deps.Gate.Lock()
		defer s.deps.Gate.Unlock()
		if !c.member() {
			return domain.ErrLifecycleMismatch
		}
		frames := h.frames.Clone()
		if err := h.responses(frames).Failed(h.output, view.Result.Code); err != nil {
			s.unknown = true
			return domain.ErrLifecycleUnsettled
		}
		h.frames = frames
	}
	if sent.NotHandedOut {
		return domain.ErrLifecycleUnavailable
	}
	return nil
}

type dispatch struct {
	Turn         turn.Snapshot
	NotHandedOut bool
}

// send durably records one exact intent, then calls Desktop once with transient
// prompt bytes. It never replays. Submitted is not provider acceptance; Accept
// remains a separately correlated observation. Errors, lost/mismatched replies
// and unknown outcomes commit sticky Unknown when possible, never another Send.
func (h *handle) send(ctx context.Context, prompt string, deadlineMillis uint64, failureResultID string) (*dispatch, error) {
	s := h.owner
	if s == nil || prompt == "" || !utf8.ValidString(prompt) || deadlineMillis == 0 || !opaque.Valid(failureResultID) {
		return nil, domain.ErrLifecycleInvalid
	}
	if s.deps.Browser == nil {
		return nil, domain.ErrLifecycleUnavailable
	}
	var target conversation.Target
	var intentDigest string
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
		// Promotion publishes these together under Gate. Validate and retain one
		// coherent snapshot before dispatch; a pre-stage read can miss promotion.
		target, intentDigest = h.target, h.digest
		if target.Mode != "" {
			digest, err := s.intentDigest(h.fixed, target, prompt)
			if err != nil || digest != intentDigest {
				return repoport.JournalEntry{}, domain.ErrLifecycleMismatch
			}
		}
		binding, err := q.ActiveBinding(h.fixed.Identity())
		if err != nil {
			return repoport.JournalEntry{}, err
		}
		after, err := q.Dispatch(binding)
		return repoport.JournalEntry{
			Binding: h.fixed,
			Kind:    journal.Dispatch,
			Before:  before,
			After:   after,
			Effect:  "send",
		}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, false); err != nil {
		return nil, err
	}
	binding := m.entry.After.Binding
	s.deps.Gate.Lock()
	if err := s.current(ctx, m); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	frozen := s.frozen
	h.prompt = ""
	s.deps.Gate.Unlock()
	var verification browser.SendVerification
	notHandedOut := false
	if !frozen && target.Mode != "" {
		request := browser.VerifySendCommand{
			Binding:            binding,
			Required:           target.Required,
			Requested:          target.Selection,
			IntentDigest:       intentDigest,
			PreviousUserTurnID: target.PreviousUserTurnID,
			PreviousReplyID:    target.PreviousReplyID,
			DeadlineMillis:     deadlineMillis,
		}
		proof, err := s.deps.Browser.VerifySend(request)
		notHandedOut = errors.Is(err, clientport.ErrNotHandedOut)
		if !notHandedOut && errors.Is(err, clientport.ErrPageGone) {
			return nil, domain.ErrLifecycleUnsettled
		}
		if !notHandedOut && (err != nil || !browser.ValidVerification(request, proof)) {
			return nil, s.fail(m)
		}
		s.deps.Gate.Lock()
		err = s.current(ctx, m)
		if err == nil && !notHandedOut && s.usedVerifications[proof.EvidenceID] {
			err = domain.ErrLifecycleUnsettled
			s.unknown = true
		}
		if err == nil && !notHandedOut {
			verification = *proof
			s.usedVerifications[proof.EvidenceID] = true
			h.verification = verification
		}
		s.deps.Gate.Unlock()
		if err != nil {
			return nil, err
		}
	}
	notSent := &clientport.SendResponse{
		VerificationID: verification.EvidenceID,
		Binding:        binding,
		Status:         clientport.NotSent,
	}
	var reply *clientport.SendResponse
	var browserErr error
	if frozen || notHandedOut {
		reply = notSent
	} else if request, err := s.authorizeSend(ctx, m, browser.SendCommand{
		Verification:   verification,
		Binding:        binding,
		IntentDigest:   intentDigest,
		Prompt:         prompt,
		DeadlineMillis: deadlineMillis,
	}); err != nil {
		// No physical call occurred. Settle through the same known not-sent
		// result path; failure to retain/commit still fences the owning mutation.
		reply = notSent
	} else {
		reply, browserErr = s.deps.Browser.Send(*request)
		if notHandedOut = errors.Is(browserErr, clientport.ErrNotHandedOut); notHandedOut {
			reply, browserErr = notSent, nil
		}
	}
	outcome := turn.UnknownOutcome
	code := "SEND_OUTCOME_UNKNOWN"
	if browserErr == nil && reply != nil && reply.Binding == binding && (target.Mode == "" || reply.VerificationID == verification.EvidenceID) {
		switch reply.Status {
		case clientport.Submitted:
			outcome = ""
		case clientport.NotSent:
			outcome, code = turn.Failed, turn.NotSent
		case clientport.SendUnknown:
		}
	}
	if err := s.effectCurrent(ctx, m); err != nil {
		return nil, err
	}
	result := turn.Result{
		ID:      failureResultID,
		Outcome: outcome,
		Code:    code,
	}
	if outcome == turn.Failed {
		// A known failure result is retained before result-ready publication.
		if s.deps.Results == nil {
			return nil, s.fail(m)
		}
		s.deps.Gate.Lock()
		currentErr := s.current(ctx, m)
		metadata := retainedConversation(h, h.output)
		s.deps.Gate.Unlock()
		if currentErr != nil {
			return nil, currentErr
		}
		if !metadata.Valid(result, nil) {
			return nil, s.fail(m)
		}
		if err := m.retainResult(ctx, result, nil, metadata); err != nil {
			return nil, err
		}
	}
	err = s.settle(ctx, m, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
		after := before
		var err error
		if outcome != "" {
			after, err = q.Finish(before.Binding, result)
		}
		return repoport.JournalEntry{
			Binding: h.fixed,
			Kind:    journal.SendSettled,
			Before:  before,
			After:   after,
			Closed:  outcome != "",
		}, err
	})
	if err != nil {
		return nil, err
	}
	return &dispatch{
		Turn:         m.entry.After,
		NotHandedOut: notHandedOut,
	}, nil
}
