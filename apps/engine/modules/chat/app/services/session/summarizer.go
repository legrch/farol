package session

// The summary turns of compactions, asked on pages the desktop drives. A
// prompt is submitted only after the record that it may have left is stored,
// and by no later call: a recorded request is only observed. The execution
// fence is up before anything can reach the conversation and comes down only
// once the turn is known to be over.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Why a summary or a retirement did not finish.
const (
	summaryStoreFailed   = "CONTEXT_SUMMARY_STORE_FAILED"
	summaryCleanupFailed = "CONTEXT_SUMMARY_CLEANUP_FAILED"
	summarySourceAbsent  = "SUMMARY_SOURCE_UNAVAILABLE"
	summarySourceMoved   = "SUMMARY_SOURCE_MOVED"
	summaryFenceAbsent   = "SUMMARY_FENCE_UNAVAILABLE"
	summaryNotSubmitted  = "SUMMARY_NOT_SUBMITTED"
	summarySignIn        = "SUMMARY_SIGN_IN_REQUIRED"
	summaryUsageLimited  = "SUMMARY_USAGE_LIMITED_AFTER_SEND"
	summaryCapability    = "SUMMARY_CAPABILITY_INVALID"
	summaryCursorMissing = "SUMMARY_SOURCE_CURSOR_MISSING"
	summaryMismatch      = "SUMMARY_SOURCE_MISMATCH"
	// The checkpoint a completed turn's answer brought with it is refused.
	summaryCheckpointRefused = "SUMMARY_CHECKPOINT_REFUSED"
	// The desktop's check refused with a code that only a completed turn gives.
	summaryCheckRefused   = "SUMMARY_CHECK_REFUSED"
	retirementStoreFailed = "CONTEXT_RETIREMENT_STORE_FAILED"
	retirementSuperseded  = "SOURCE_RETIREMENT_SUPERSEDED"
)

// SummaryDependencies are what the summary turns need of the outside.
type SummaryDependencies struct {
	Traces repo.ContextTraces
	// Checkpoints is where an earlier checkpoint's own record is read.
	Checkpoints repo.ContextCheckpoints
	Pages       client.ContextPages
	Fence       client.ContextFence
	// Gate guards the maps of these turns only. Nothing is called under it.
	Gate owner.Gate
}

// SummaryTurns is the provider that summarizes on a ChatGPT page. It is the
// engine of continuity.
type SummaryTurns struct {
	deps SummaryDependencies
	// What the process holds of each operation.
	held       map[summaryKey]heldPage
	dispatched map[summaryKey]bool
	received   map[summaryKey]session.Summary
	pending    map[summaryKey]client.PageTurn
	// unsent holds the code of an ask of which nothing left and whose attempt
	// is still to be removed: its record alone would read as one that may have.
	unsent map[summaryKey]string
}

type summaryKey struct{ owner, task, thread, session, operation string }

// heldPage is the page of an operation. An owned one was made for it alone.
type heldPage struct {
	ref   client.PageRef
	owned bool
}

func NewSummaryTurns(deps SummaryDependencies) *SummaryTurns {
	return &SummaryTurns{
		deps: deps, held: map[summaryKey]heldPage{}, dispatched: map[summaryKey]bool{},
		received: map[summaryKey]session.Summary{}, pending: map[summaryKey]client.PageTurn{},
		unsent: map[summaryKey]string{},
	}
}

func keyOf(b session.Binding, operation string) summaryKey {
	return summaryKey{b.OwnerID, b.TaskID, b.HostThreadID, b.SessionID, operation}
}

func (s *SummaryTurns) lock() func() {
	s.deps.Gate.Lock()
	return s.deps.Gate.Unlock
}

func (s *SummaryTurns) page(key summaryKey) (heldPage, bool) {
	defer s.lock()()
	held, ok := s.held[key]
	return held, ok
}

func (s *SummaryTurns) hold(key summaryKey, held heldPage) {
	defer s.lock()()
	s.held[key] = held
}

// Select takes the task's own page when it holds a conversation, and the kept
// history otherwise.
func (s *SummaryTurns) Select(ctx context.Context, binding session.Binding, _ session.Variant, _ []any) (session.Source, error) {
	view, found, err := s.deps.Pages.Open(ctx, client.PageRef{Binding: binding, Source: session.RetainedAgent})
	if err != nil {
		return "", err
	}
	if found && view.Retained != "" {
		return session.RetainedAgent, nil
	}
	return session.CanonicalHistory, nil
}

func blocked(code string) (session.SummaryReceipt, error) {
	return session.SummaryReceipt{Outcome: session.ReceiptBlocked, Code: code}, nil
}

// refusedCheck is a compaction the desktop's check refused. The check sees no
// turn, so what it says is never stored as a code that says one is over.
func refusedCheck(code string) (session.SummaryReceipt, error) {
	if turnOver(code) {
		code = summaryCheckRefused
	}
	return blocked(code)
}

func unsettled(code string) (session.SummaryReceipt, error) {
	return session.SummaryReceipt{Outcome: session.ReceiptUnknown, Code: code}, nil
}

func unsent(code string) (session.SummaryReceipt, error) {
	return session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted, Code: code}, nil
}

// completedReceipt answers a kept summary. The route alias is no observed
// model or effort, so both stay null.
func completedReceipt(summary session.Summary, boundary string) (session.SummaryReceipt, error) {
	return session.SummaryReceipt{
		Outcome: session.ReceiptCompleted, ProviderOperationID: summary.ProviderOperationID,
		SourceCursor: summary.SourceCursor, Content: summary.Content.Value(),
		Summarizer: session.Object{
			{Name: "engine", Value: "current_chatgpt"}, {Name: "provider", Value: "chatgpt-web"},
			{Name: "observedModel", Value: nil}, {Name: "observedEffort", Value: nil},
			{Name: "providerOperationId", Value: summary.ProviderOperationID},
			{Name: "sourceBoundary", Value: boundary}, {Name: "sourceCursor", Value: summary.SourceCursor},
		},
	}, nil
}

func fits(ask session.SummaryAsk, original session.Original) bool {
	return ask.Binding == original.Binding && ask.Request.OperationID == original.OperationID &&
		ask.Request.Source == original.Source && ask.Request.SourceBoundary == original.SourceBoundary
}

func shownURL(view client.PageView) string {
	if view.Current != "" {
		return view.Current
	}
	return view.Retained
}

// shown is the conversation a held page shows.
func (s *SummaryTurns) shown(ctx context.Context, ref client.PageRef) (client.PageView, bool) {
	view, found, err := s.deps.Pages.Open(ctx, ref)
	return view, err == nil && found
}

func text(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func stated(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// errContradicted refuses a note of a send that is not the prepared one.
var errContradicted = errors.New("context_summary_note_contradicted")

// admits says whether what a page notes of a send agrees with the attempt: its
// address is the one the attempt was prepared from, and no id it recorded
// differs. An attempt prepared without an address takes its first one.
func admits(a session.Attempt, turn client.PageTurn) bool {
	differs := func(kept *string, said string) bool { return kept != nil && said != "" && *kept != said }
	if a.ConversationURL != nil && *a.ConversationURL != turn.URL {
		return false
	}
	return !differs(a.TurnUserID, turn.UserID) && !differs(a.TurnAssistantID, turn.AssistantID)
}

// advanced is the attempt with what the page now says of it. What an earlier
// record fixed is never taken back or replaced.
func advanced(a session.Attempt, phase session.Progress, url string, turn client.PageTurn) session.Attempt {
	a.Phase = phase
	for _, field := range []struct {
		into  **string
		value string
	}{{&a.ConversationURL, url}, {&a.TurnUserID, turn.UserID}, {&a.TurnAssistantID, turn.AssistantID}} {
		if field.value != "" && stated(*field.into) == "" {
			*field.into = text(field.value)
		}
	}
	return a
}

// Request submits the summary of a compaction once. Every later call, in this
// process or another, only observes it.
func (s *SummaryTurns) Request(ctx context.Context, ask session.SummaryAsk, original session.Original) (session.SummaryReceipt, error) {
	if !fits(ask, original) {
		return blocked(summaryCapability)
	}
	// What is recorded is recorded even when the call is given up. The pages
	// keep the caller's context, so that a close can end a wait on one.
	record := context.WithoutCancel(ctx)
	binding, operation := original.Binding, original.OperationID
	key := keyOf(binding, operation)
	release := s.lock()
	dispatched := s.dispatched[key]
	release()
	if dispatched {
		return s.observe(ctx, original)
	}
	// Until the send nothing was typed, so what fails before it leaves the
	// summary unsent and not refused: a refusal is stored for good.
	_, stored, err := s.deps.Traces.Summary(record, binding, operation)
	if err != nil {
		return unsent(summaryStoreFailed)
	}
	_, recorded, err := s.deps.Traces.Attempt(record, binding, operation)
	if err != nil {
		return unsent(summaryStoreFailed)
	}
	if stored || recorded {
		return s.observe(ctx, original)
	}
	switch refusal, err := s.deps.Pages.Check(ctx, original); {
	case err != nil:
		return unsent(summarySourceAbsent)
	case refusal != "":
		return refusedCheck(refusal)
	}

	held, ok := s.page(key)
	if !ok {
		held = heldPage{
			ref:   client.PageRef{Binding: binding, OperationID: operation, Source: original.Source},
			owned: original.Source == session.CanonicalHistory,
		}
	}
	view, found, err := s.deps.Pages.Open(ctx, held.ref)
	if err != nil || !found {
		return unsent(summarySourceAbsent)
	}
	s.hold(key, held)
	prepared := shownURL(view)
	attempt := session.Attempt{
		OperationID: operation, Binding: binding, Source: original.Source,
		SourceBoundary: original.SourceBoundary, Phase: session.Prepared, ConversationURL: text(prepared),
	}
	withdraw := func(code string) (session.SummaryReceipt, error) {
		return s.withdrawn(ctx, binding, operation, code)
	}
	// A write that was not proven may have left the record.
	if s.deps.Traces.PutAttempt(record, attempt) != nil {
		return withdraw(summaryStoreFailed)
	}
	// The raise keeps the caller's context too: it may wait for another raise.
	if s.deps.Fence.Raise(ctx, operation, binding.TaskID) != nil {
		// A raise whose reply was lost may stand.
		return withdraw(summaryFenceAbsent)
	}
	// A retained page is a live surface: a prompt never goes into another
	// conversation than the one the attempt was prepared from.
	if view, found = s.shown(ctx, held.ref); !found || shownURL(view) != prepared {
		return withdraw(summarySourceMoved)
	}

	release = s.lock()
	s.dispatched[key] = true
	release()
	ref := held.ref
	ref.URL = prepared
	contradicted := false
	answer, err := s.deps.Pages.Send(ctx, ref, original, func(turn client.PageTurn) error {
		// A refused note stores nothing, and none is granted after it: the
		// page does not press Send.
		if contradicted || !admits(attempt, turn) {
			contradicted = true
			return errContradicted
		}
		next := advanced(attempt, session.PossibleSend, turn.URL, turn)
		if err := s.deps.Traces.PutAttempt(record, next); err != nil {
			return err
		}
		attempt = next
		return nil
	})
	if contradicted {
		// Refused before any note was granted, nothing was pressed. Refused
		// after one, the turn may run elsewhere than recorded: a completion
		// proves nothing here.
		if attempt.Phase == session.Prepared {
			return withdraw(summarySourceMoved)
		}
		if answer.State == client.PageCompleted {
			answer.State = client.PageUnknown
		}
	}
	if err != nil {
		// The page presses Send only after a note is granted, and none is once
		// Send has returned: with the attempt still prepared nothing was
		// submitted. Past that it may still be running: the fence stays up.
		if (errors.Is(err, client.ErrAskUntaken) || errors.Is(err, client.ErrAskLost)) && attempt.Phase == session.Prepared {
			return withdraw(summaryNotSubmitted)
		}
		return unsettled(unresolved)
	}
	switch answer.State {
	case client.PageNotSubmitted, client.PageSignedOut:
		code := summarySignIn
		if answer.State == client.PageNotSubmitted {
			if code = answer.Code; code == "" {
				code = summaryNotSubmitted
			}
		}
		return withdraw(code)
	case client.PageCompleted:
		return s.settle(ctx, key, original, answer)
	}
	url := ""
	if view, found := s.shown(ctx, held.ref); found {
		url = shownURL(view)
	}
	// The earlier record stays fail closed when this one cannot be written.
	_ = s.deps.Traces.PutAttempt(record, advanced(attempt, session.SentUnknown, url, answer.Turn))
	if answer.Turn.UserID != "" {
		release = s.lock()
		s.pending[key] = answer.Turn
		release()
	}
	if answer.Code == "CHATGPT_USAGE_LIMITED" {
		return unsettled(summaryUsageLimited)
	}
	return unsettled(unresolved)
}

// withdrawn clears all that an ask of which nothing left still holds: its
// fence, the page made for it, its mark and its attempt. An attempt that cannot
// be removed concludes nothing, and that nothing left is held until it is.
func (s *SummaryTurns) withdrawn(ctx context.Context, binding session.Binding, operation, code string) (session.SummaryReceipt, error) {
	key := keyOf(binding, operation)
	s.lower(ctx, operation)
	// A page that cannot be disposed of stays with the desktop that holds it:
	// that refuses nothing.
	_ = s.released(ctx, key)
	release := s.lock()
	delete(s.dispatched, key)
	s.unsent[key] = code
	release()
	if s.deps.Traces.DeleteAttempt(context.WithoutCancel(ctx), binding, operation) != nil {
		return session.SummaryReceipt{}, client.ErrSummaryUnread
	}
	release = s.lock()
	delete(s.unsent, key)
	release()
	return unsent(code)
}

// Observe says what became of a summary request. It never submits.
func (s *SummaryTurns) Observe(ctx context.Context, ask session.SummaryAsk, original session.Original) (session.SummaryReceipt, error) {
	if !fits(ask, original) {
		return blocked(summaryCapability)
	}
	return s.observe(ctx, original)
}

// Known answers what is known of a summary without its page: a kept one, or
// that none left. It sends nothing and reads no page.
func (s *SummaryTurns) Known(ctx context.Context, ask session.SummaryAsk, original session.Original) (session.SummaryReceipt, bool, error) {
	if !fits(ask, original) {
		return session.SummaryReceipt{}, false, nil
	}
	return s.known(ctx, original)
}

// known answers from a result this process received, from a kept summary, or
// from proof that nothing left.
func (s *SummaryTurns) known(ctx context.Context, original session.Original) (session.SummaryReceipt, bool, error) {
	record := context.WithoutCancel(ctx)
	binding, operation := original.Binding, original.OperationID
	key := keyOf(binding, operation)
	unread := func() (session.SummaryReceipt, bool, error) {
		return session.SummaryReceipt{}, false, client.ErrSummaryUnread
	}
	answered := func(receipt session.SummaryReceipt, err error) (session.SummaryReceipt, bool, error) {
		return receipt, err == nil, err
	}
	release := s.lock()
	received, ok := s.received[key]
	code, unpressed := s.unsent[key]
	_, pending := s.pending[key]
	release()
	if ok {
		// Only the local publication is tried again.
		_ = s.deps.Traces.PutSummary(record, received)
		return answered(completedReceipt(received, original.SourceBoundary))
	}
	summary, stored, err := s.deps.Traces.Summary(record, binding, operation)
	switch {
	case err != nil:
		return unread()
	case stored:
		// A kept summary proves its turn over: what is left of the send goes
		// with its fence. One that cannot be removed stays for a later look.
		if s.deps.Traces.DeleteAttempt(record, binding, operation) == nil {
			s.lower(ctx, operation)
		}
		return answered(completedReceipt(summary, original.SourceBoundary))
	case unpressed:
		return answered(s.withdrawn(ctx, binding, operation, code))
	case pending:
		return session.SummaryReceipt{}, false, nil
	}
	// The attempt is durable before anything can be typed: with none, and no
	// turn held here, nothing left.
	attempt, recorded, err := s.deps.Traces.Attempt(record, binding, operation)
	switch {
	case err != nil:
		return unread()
	case !recorded || attempt.Phase == session.Prepared:
		return answered(s.withdrawn(ctx, binding, operation, summaryNotSubmitted))
	}
	return session.SummaryReceipt{}, false, nil
}

// observe answers what is known without the page, and otherwise from the
// correlated turn the attempt names.
func (s *SummaryTurns) observe(ctx context.Context, original session.Original) (session.SummaryReceipt, error) {
	if receipt, known, err := s.known(ctx, original); known || err != nil {
		return receipt, err
	}
	record := context.WithoutCancel(ctx)
	binding, operation := original.Binding, original.OperationID
	key := keyOf(binding, operation)
	release := s.lock()
	turn, pending := s.pending[key]
	held, leased := s.held[key]
	release()

	var attempt session.Attempt
	var err error
	recorded := false
	if !pending || !leased {
		if attempt, recorded, err = s.deps.Traces.Attempt(record, binding, operation); err != nil {
			return session.SummaryReceipt{}, client.ErrSummaryUnread
		}
		switch refusal, err := s.deps.Pages.Check(ctx, original); {
		case err != nil:
			return unsettled(unresolved)
		case refusal != "":
			// A prompt over its budget still leaves the sent one unresolved.
			if refusal != string(BudgetExceeded) {
				return refusedCheck(refusal)
			}
		case recorded && attempt.TurnUserID != nil:
			recordedURL := stated(attempt.ConversationURL)
			ref := client.PageRef{Binding: binding, OperationID: operation, Source: original.Source, URL: recordedURL}
			if original.Source == session.CanonicalHistory && recordedURL == "" {
				break
			}
			view, found := s.shown(ctx, ref)
			if found && (recordedURL == "" || view.Retained == "" || view.Retained == recordedURL) {
				ref.URL = ""
				held, leased = heldPage{ref: ref, owned: original.Source == session.CanonicalHistory}, true
				turn, pending = client.PageTurn{UserID: *attempt.TurnUserID, AssistantID: stated(attempt.TurnAssistantID)}, true
				release = s.lock()
				s.held[key], s.pending[key], s.dispatched[key] = held, turn, true
				release()
			}
		}
	}
	if !pending || !leased {
		return unsettled(unresolved)
	}
	// A summary that may still be running on its page keeps its fence.
	if s.deps.Fence.Raise(ctx, operation, binding.TaskID) != nil {
		// A wait that a close ended says nothing about the summary.
		if ctx.Err() != nil {
			return unsettled(unresolved)
		}
		return blocked(summaryFenceAbsent)
	}
	answer, err := s.deps.Pages.Observe(ctx, held.ref, original, turn)
	if err != nil {
		return unsettled(unresolved)
	}
	if answer.State != client.PageCompleted {
		if recorded {
			url := ""
			if view, found := s.shown(ctx, held.ref); found {
				url = shownURL(view)
			}
			_ = s.deps.Traces.PutAttempt(record, advanced(attempt, session.SentUnknown, url, answer.Turn))
		}
		return unsettled(unresolved)
	}
	return s.settle(ctx, key, original, answer)
}

// settle takes a completed turn. The turn the attempt fixed is over whatever
// its output was worth; another one says nothing about it, so the attempt and
// its fence stay as they are.
func (s *SummaryTurns) settle(ctx context.Context, key summaryKey, original session.Original, answer client.PageAnswer) (session.SummaryReceipt, error) {
	switch agrees, err := s.recorded(ctx, original, answer.Turn); {
	case err != nil:
		return session.SummaryReceipt{}, err
	case !agrees:
		return unsettled(unresolved)
	}
	receipt, err := s.accept(ctx, key, original, answer)
	if err != nil {
		return session.SummaryReceipt{}, err
	}
	// An unusable output keeps its attempt and its fence until the caller has
	// stored that the compaction is blocked: see Conclude.
	if receipt.Outcome == session.ReceiptCompleted {
		s.lower(ctx, original.OperationID)
	}
	return receipt, nil
}

// Conclude takes away what a finished turn left that nothing will use: its
// page, its summary, its attempt, and only then its fence.
func (s *SummaryTurns) Conclude(ctx context.Context, ask session.SummaryAsk) error {
	binding, operation := ask.Binding, ask.Request.OperationID
	key := keyOf(binding, operation)
	// A page that cannot be disposed of stays with the desktop that holds it.
	_ = s.released(ctx, key)
	record := context.WithoutCancel(ctx)
	if err := s.deps.Traces.DeleteSummary(record, binding, operation); err != nil {
		return err
	}
	if err := s.deps.Traces.DeleteAttempt(record, binding, operation); err != nil {
		return err
	}
	release := s.lock()
	delete(s.pending, key)
	delete(s.received, key)
	delete(s.unsent, key)
	release()
	s.lower(ctx, operation)
	return nil
}

// recorded says whether a completed turn is the one the stored attempt names:
// the same conversation and messages, wherever the page has moved since. An
// attempt that cannot be read says neither.
func (s *SummaryTurns) recorded(ctx context.Context, original session.Original, turn client.PageTurn) (bool, error) {
	attempt, found, err := s.deps.Traces.Attempt(context.WithoutCancel(ctx), original.Binding, original.OperationID)
	if err != nil {
		return false, client.ErrSummaryUnread
	}
	agrees := func(kept *string, said string) bool { return kept == nil || *kept == said }
	return found && agrees(attempt.ConversationURL, turn.URL) && agrees(attempt.TurnUserID, turn.UserID) &&
		agrees(attempt.TurnAssistantID, turn.AssistantID), nil
}

// lower takes a fence down. One that cannot be lowered stays up: fail closed.
func (s *SummaryTurns) lower(ctx context.Context, operation string) {
	_ = s.deps.Fence.Lower(context.WithoutCancel(ctx), operation)
}

// released disposes of the page an operation owns.
func (s *SummaryTurns) released(ctx context.Context, key summaryKey) bool {
	held, ok := s.page(key)
	if !ok || !held.owned {
		return true
	}
	if s.deps.Pages.Dispose(ctx, held.ref) != nil {
		return false
	}
	defer s.lock()()
	delete(s.held, key)
	return true
}

func digestText(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func sourceCursor(url string) string { return "conversation:" + digestText(url) }

// carried is the content of the checkpoint a history brings with it, or nil.
// What came with the answer counts only where the stored history names that
// checkpoint; a history that names none carries none. One bound elsewhere, or
// another than the history names, is refused. The store's own record of that checkpoint, where it has one, outweighs what
// came back over the host's wire, which is used only once that record is proven
// absent. A record that cannot be read is ErrSummaryUnread.
func (s *SummaryTurns) carried(ctx context.Context, original session.Original, brought any) (*session.Content, error) {
	if brought == nil {
		return nil, nil
	}
	envelope, err := session.ValidateEnvelope(brought, contentBytes)
	if err != nil {
		return nil, err
	}
	named := session.Checkpoints(original.History)
	switch {
	case envelope.Binding != original.Binding:
		return nil, session.BindingMismatch
	case len(named) == 0:
		return nil, nil
	case !slices.Contains(named, envelope.CheckpointID):
		return nil, session.SourceMismatch
	}
	kept, found, err := s.deps.Checkpoints.Checkpoint(context.WithoutCancel(ctx), original.Binding, envelope.CheckpointID)
	switch {
	case err != nil:
		return nil, client.ErrSummaryUnread
	case found:
		return &kept.Content, nil
	}
	return &envelope.Content, nil
}

// accept judges the output of a completed turn and keeps it. The conversation
// it is bound to is the one the turn ended in; no later read of the page is.
// An error concludes nothing: the turn is to be observed again.
func (s *SummaryTurns) accept(ctx context.Context, key summaryKey, original session.Original, answer client.PageAnswer) (session.SummaryReceipt, error) {
	refuse := func(code string) (session.SummaryReceipt, error) {
		if !s.released(ctx, key) {
			code = summaryCleanupFailed
		}
		return blocked(code)
	}
	candidate, ok := session.Parse([]byte(answer.Output))
	if !ok {
		return refuse(session.ContentInvalid.Error())
	}
	content, err := session.ValidateContent(candidate, contentBytes)
	if err != nil {
		return refuse(err.Error())
	}
	// Nothing verified that an attachment the model names can be read, and the
	// host's own record, not the model's prose, decides which effects are
	// unknown and which receipts exist.
	for i := range content.AttachmentRefs {
		content.AttachmentRefs[i].Availability = "unavailable"
	}
	carried, err := s.carried(ctx, original, answer.Carried)
	switch {
	case errors.Is(err, client.ErrSummaryUnread):
		// The page stays held, and its turn is asked for again.
		if answer.Turn.UserID != "" {
			release := s.lock()
			s.pending[key] = answer.Turn
			release()
		}
		return session.SummaryReceipt{}, err
	case err != nil:
		return refuse(summaryCheckpointRefused)
	}
	facts := session.Proven(original.History, carried)
	if content, err = session.Reconcile(content, facts, contentBytes); err != nil {
		return refuse(err.Error())
	}
	url := answer.Turn.URL
	if url == "" {
		return refuse(summaryCursorMissing)
	}
	identity := digestText(string(session.Encode([]any{original.OperationID, original.SourceBoundary, url})))
	summary := session.Summary{
		OperationID: original.OperationID, Binding: original.Binding,
		ProviderOperationID: "summary-" + identity[:40], SourceCursor: sourceCursor(url), Content: content,
	}
	release := s.lock()
	delete(s.pending, key)
	s.received[key] = summary
	release()
	if s.deps.Traces.PutSummary(context.WithoutCancel(ctx), summary) == nil {
		_ = s.deps.Traces.DeleteAttempt(context.WithoutCancel(ctx), original.Binding, original.OperationID)
	}
	return completedReceipt(summary, original.SourceBoundary)
}

// Retire detaches the conversation a finished compaction replaced. A newer
// conversation is never touched.
func (s *SummaryTurns) Retire(ctx context.Context, ask session.RetirementAsk, original session.Original) (session.Receipt, error) {
	refused := func(code string) (session.Receipt, error) {
		return session.Receipt{Outcome: session.ReceiptBlocked, Code: code}, nil
	}
	uncertain := func() (session.Receipt, error) {
		return session.Receipt{Outcome: session.ReceiptUnknown, Code: retirementUnknown}, nil
	}
	if ask.OperationID != original.OperationID || ask.Binding != original.Binding {
		return refused(summaryMismatch)
	}
	record := context.WithoutCancel(ctx)
	binding, operation := ask.Binding, ask.OperationID
	key := keyOf(binding, operation)
	retained := original.Source == session.RetainedAgent
	resolve := func() (held heldPage, leased, found bool) {
		if held, leased = s.page(key); leased {
			return held, true, true
		}
		if !retained {
			return held, false, false
		}
		held = heldPage{ref: client.PageRef{Binding: binding, OperationID: operation, Source: original.Source}}
		_, found = s.shown(ctx, held.ref)
		return held, false, found
	}
	held, leased, found := resolve()
	// A retained source is proven through its page only: without one nothing
	// shows the conversation was left, and a later run could restore it.
	if !found && retained {
		return uncertain()
	}
	detach := ""
	if found {
		committed, ok, err := s.deps.Traces.Retirement(record, binding)
		if err != nil {
			return refused(retirementStoreFailed)
		}
		cursor := ""
		if ok && committed.OperationID == operation && committed.Epoch == ask.Epoch {
			// Committed before any reset: exactly this source is detached.
			cursor = committed.SourceCursor
		} else {
			summary, have, err := s.kept(record, key, binding, operation)
			if err != nil {
				return refused(retirementStoreFailed)
			}
			if !have {
				// The turn completed and its result was never published: the
				// attempt is enough to observe it again.
				recovered, _ := s.observe(ctx, original)
				if recovered.Outcome == session.ReceiptCompleted {
					if summary, have, err = s.kept(record, key, binding, operation); err != nil {
						return refused(retirementStoreFailed)
					}
					if held, leased, found = resolve(); !found {
						return uncertain()
					}
				}
			}
			view, ok := s.shown(ctx, held.ref)
			url := ""
			if ok {
				url = shownURL(view)
			}
			switch {
			case have && url != "" && summary.SourceCursor != sourceCursor(url):
				return refused(retirementSuperseded)
			case !have || url == "":
				return uncertain()
			}
			// The reset clears the page's identity, so the proof is made
			// durable first: a retry finishes this same retirement.
			if s.deps.Traces.PutRetirement(record, session.Retirement{
				OperationID: operation, Binding: binding, Epoch: ask.Epoch, SourceCursor: summary.SourceCursor,
			}) != nil {
				return refused(retirementStoreFailed)
			}
			cursor = summary.SourceCursor
		}
		view, ok := s.shown(ctx, held.ref)
		if !ok {
			return uncertain()
		}
		if detach = shownURL(view); detach != "" && sourceCursor(detach) != cursor {
			return refused(retirementSuperseded)
		}
	}
	switch {
	case leased && held.owned:
		if s.deps.Pages.Dispose(ctx, held.ref) != nil {
			return uncertain()
		}
	// A kept page that shows nothing is asked too: the desktop answers only
	// once the address it stored is cleared.
	case found:
		ref := held.ref
		ref.URL = detach
		reset, err := s.deps.Pages.Reset(ctx, ref)
		if err != nil {
			return uncertain()
		}
		if !reset {
			return refused(retirementSuperseded)
		}
	}
	if s.deps.Traces.DeleteSummary(record, binding, operation) != nil || s.deps.Traces.DeleteAttempt(record, binding, operation) != nil {
		return refused(summaryCleanupFailed)
	}
	release := s.lock()
	delete(s.held, key)
	delete(s.dispatched, key)
	delete(s.received, key)
	delete(s.pending, key)
	delete(s.unsent, key)
	release()
	// The operation is over: its fence has no owner.
	s.lower(ctx, operation)
	return session.Receipt{Outcome: session.ReceiptRetired}, nil
}

// kept is the summary of an operation, received or stored.
func (s *SummaryTurns) kept(ctx context.Context, key summaryKey, binding session.Binding, operation string) (session.Summary, bool, error) {
	release := s.lock()
	summary, ok := s.received[key]
	release()
	if ok {
		return summary, true, nil
	}
	return s.deps.Traces.Summary(ctx, binding, operation)
}

var _ client.ContextEngine = (*SummaryTurns)(nil)
