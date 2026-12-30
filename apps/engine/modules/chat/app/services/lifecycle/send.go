package lifecycle

import (
	"context"
	"errors"
	"unicode/utf8"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// SendCommand is the transient prompt of one admitted turn and the result ID a
// known not-sent failure takes.
type SendCommand struct {
	Admission       *Handle
	Prompt          string
	DeadlineMillis  uint64
	FailureResultID string
}

// SendResult has the turn as its Send left it. NotHandedOut: no browser was given
// the message, and the turn ended as not sent.
type SendResult struct {
	Turn         turn.Snapshot
	NotHandedOut bool
}

// Send durably records one exact intent, then calls Desktop once with transient
// prompt bytes. It never replays. Submitted is not provider acceptance; Accept
// remains a separately correlated observation. Errors, lost/mismatched replies
// and unknown outcomes commit sticky Unknown when possible, never another Send.
func (s *Service) Send(ctx context.Context, cmd SendCommand) (*SendResult, error) {
	h, prompt, deadlineMillis, failureResultID := cmd.Admission, cmd.Prompt, cmd.DeadlineMillis, cmd.FailureResultID
	if s == nil || prompt == "" || !utf8.ValidString(prompt) || deadlineMillis == 0 || !opaque.Valid(failureResultID) {
		return nil, Invalid
	}
	if s.deps.Browser == nil {
		return nil, Unavailable
	}
	if h == nil || h.owner != s {
		return nil, Invalid
	}
	var target conversation.Target
	var intentDigest string
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		// Promotion publishes these together under Gate. Validate and retain one
		// coherent snapshot before dispatch; a pre-stage read can miss promotion.
		target, intentDigest = h.target, h.digest
		if target.Mode != "" {
			var retained *retainedContinuation
			if h.conversation != nil {
				retained = h.conversation.retained
			}
			digest, err := s.conversationDigest(h.fixed, target, prompt, retained)
			if err != nil || digest != intentDigest {
				return repo.JournalEntry{}, Mismatch
			}
		}
		binding, err := q.ActiveBinding(identity(h.fixed))
		if err != nil {
			return repo.JournalEntry{}, err
		}
		after, err := q.Dispatch(binding)
		return repo.JournalEntry{Binding: h.fixed, Kind: "dispatch", Before: before, After: after, Effect: "send"}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, false); err != nil {
		return nil, err
	}
	if err := s.effectCurrent(ctx, m); err != nil {
		return nil, err
	}
	binding := browserBinding(m.entry.After.Binding)
	s.deps.Gate.Lock()
	h.prompt = ""
	s.deps.Gate.Unlock()
	var verification browser.SendVerification
	notHandedOut := false
	if target.Mode != "" {
		request := browser.VerifySendRequest{Binding: binding, Required: target.Required, Requested: target.Selection, IntentDigest: intentDigest, PreviousUserTurnID: target.PreviousUserTurnID, PreviousReplyID: target.PreviousReplyID, DeadlineMillis: deadlineMillis}
		proof, err := s.deps.Browser.VerifySend(request)
		notHandedOut = errors.Is(err, client.ErrNotHandedOut)
		if !notHandedOut && errors.Is(err, client.ErrPageGone) {
			return nil, pageGone()
		}
		if !notHandedOut && (err != nil || !browser.ValidVerification(request, proof)) {
			return nil, s.fail(m)
		}
		s.deps.Gate.Lock()
		err = s.current(ctx, m)
		if err == nil && !notHandedOut && s.usedVerifications[proof.EvidenceID] {
			err = Unsettled
			s.unknown = true
		}
		if err == nil && !notHandedOut {
			verification = *proof
			s.usedVerifications[proof.EvidenceID] = true
			h.verification = verification
			h.prompt = ""
		}
		s.deps.Gate.Unlock()
		if err != nil {
			return nil, err
		}
	}
	notSent := &client.SendResponse{VerificationID: verification.EvidenceID, Binding: binding, Status: client.NotSent}
	var reply *client.SendResponse
	var browserErr error
	if notHandedOut {
		reply = notSent
	} else if request, err := s.authorizeSend(ctx, m, client.SendRequest{Verification: verification, Binding: binding, IntentDigest: intentDigest, Prompt: prompt, DeadlineMillis: deadlineMillis}); err != nil {
		// No physical call occurred. Settle through the same known not-sent
		// result path; failure to retain/commit still fences the owning mutation.
		reply = notSent
	} else {
		reply, browserErr = s.deps.Browser.Send(*request)
		if notHandedOut = errors.Is(browserErr, client.ErrNotHandedOut); notHandedOut {
			reply, browserErr = notSent, nil
		}
	}
	outcome := turn.UnknownOutcome
	code := "SEND_OUTCOME_UNKNOWN"
	if browserErr == nil && reply != nil && reply.Binding == binding && (target.Mode == "" || reply.VerificationID == verification.EvidenceID) {
		switch reply.Status {
		case client.Submitted:
			outcome = ""
		case client.NotSent:
			outcome, code = turn.Failed, turn.NotSent
		case client.SendUnknown:
		}
	}
	if err := s.effectCurrent(ctx, m); err != nil {
		return nil, err
	}
	result := turn.Result{ID: failureResultID, Outcome: outcome, Code: code}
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
		if err := s.retainResult(ctx, m, store.RetainRequest{Binding: h.fixed, Result: result, Conversation: metadata}); err != nil {
			return nil, err
		}
	}
	err = s.settle(ctx, m, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after := before
		var err error
		if outcome != "" {
			after, err = q.Finish(before.Binding, result)
		}
		return repo.JournalEntry{Binding: h.fixed, Kind: "send-settled", Before: before, After: after, Closed: outcome != ""}, err
	})
	if err != nil {
		return nil, err
	}
	return &SendResult{Turn: m.entry.After, NotHandedOut: notHandedOut}, nil
}

func (s *Service) effectCurrent(ctx context.Context, m *mutation) error {
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	return s.current(ctx, m)
}

// This is not a public arbitrary-effect callback. Only the two narrow browser
// methods above can settle their own already committed intent.
func (s *Service) settle(ctx context.Context, m *mutation, derive func(*turn.Queue, turn.Snapshot) (repo.JournalEntry, error)) error {
	s.deps.Gate.Lock()
	if err := s.current(ctx, m); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	candidate := s.queue.Clone()
	entry, err := derive(candidate, m.entry.After)
	if err != nil {
		s.unknown = true
		s.deps.Gate.Unlock()
		return Unsettled
	}
	m.candidate, m.entry = candidate, entry
	if entry.Closed {
		m.handle.closed = true
	}
	s.deps.Gate.Unlock()
	return s.commit(ctx, m, true)
}

func browserLease(r turn.Reservation) browser.Lease {
	i := r.Identity
	return browser.Lease{Identity: browser.RequestIdentity{ProfileID: i.ProfileID, OwnerID: i.OwnerID, SessionID: i.SessionID, TaskID: i.TaskID, TurnID: i.TurnID, OperationID: i.OperationID, TurnGeneration: i.Generation}, BackendGeneration: r.BackendGeneration, SlotOrdinal: r.Ordinal, SlotGeneration: r.Generation}
}
func browserBinding(b turn.Binding) browser.Binding {
	d := b.Document
	return browser.Binding{ProviderState: browser.ProviderState(d.ProviderState), Lease: browserLease(b.Reservation), ViewID: d.ViewID, ViewGeneration: d.ViewGeneration, DocumentGeneration: d.DocumentGeneration, ConversationID: d.ConversationID}
}

func sameConversationOwner(a, b turn.TurnBinding) bool {
	return a.ProfileID == b.ProfileID && a.BackendGeneration == b.BackendGeneration && a.OwnerID == b.OwnerID && a.SessionID == b.SessionID && a.TaskID == b.TaskID && a.TaskEpoch == b.TaskEpoch && a.ParticipantID == b.ParticipantID
}
