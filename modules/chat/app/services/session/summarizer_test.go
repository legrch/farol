package session

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/session"
)

// traces keeps what a summary turn records; fail names one call that fails.
type traces struct {
	attempts    map[string]session.Attempt
	summaries   map[string]session.Summary
	retirements map[session.Binding]session.Retirement
	fail        string
}

func (t *traces) err(call string) error {
	if t.fail == call {
		return failed
	}
	return nil
}

func (t *traces) Attempt(_ context.Context, _ session.Binding, op string) (session.Attempt, bool, error) {
	a, ok := t.attempts[op]
	return a, ok, t.err("attempt")
}

func (t *traces) PutAttempt(ctx context.Context, a session.Attempt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.err("put " + string(a.Phase)); err != nil {
		return err
	}
	t.attempts[a.OperationID] = a
	return nil
}

func (t *traces) DeleteAttempt(_ context.Context, _ session.Binding, op string) error {
	if err := t.err("deleteAttempt"); err != nil {
		return err
	}
	delete(t.attempts, op)
	return nil
}

func (t *traces) Summary(_ context.Context, _ session.Binding, op string) (session.Summary, bool, error) {
	s, ok := t.summaries[op]
	return s, ok, t.err("summary")
}

func (t *traces) PutSummary(ctx context.Context, s session.Summary) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.err("putSummary"); err != nil {
		return err
	}
	t.summaries[s.OperationID] = s
	return nil
}

func (t *traces) DeleteSummary(_ context.Context, _ session.Binding, op string) error {
	delete(t.summaries, op)
	return t.err("deleteSummary")
}

func (t *traces) Retirement(_ context.Context, b session.Binding) (session.Retirement, bool, error) {
	r, ok := t.retirements[b]
	return r, ok, t.err("retirement")
}

func (t *traces) PutRetirement(_ context.Context, r session.Retirement) error {
	if err := t.err("putRetirement"); err != nil {
		return err
	}
	t.retirements[r.Binding] = r
	return nil
}

// pages is the desktop's side of the summary turns.
type pages struct {
	view       client.PageView
	moved      string // the conversation shown once the fence is up
	gone       bool
	refusal    string
	sends      int
	observes   int
	resets     []string
	disposed   int
	answer     client.PageAnswer
	lost       bool // the answer to a sent prompt never arrives
	unobserved bool
	quit       context.CancelFunc // ends the call while its turn runs
	after      string             // the conversation shown once the turn ended
	correlated string             // the address noted with the turn, when another
	// What an ask that got no answer says, and whether the page had noted the
	// send before a submit failed.
	checkErr, openErr, sendErr error
	noted                      bool
	// resetErr: the reset is made and the desktop could not say it is kept.
	resetErr error
	// ending runs as a turn ends, before its answer is taken.
	ending func()
}

func (p *pages) Check(context.Context, session.Original) (string, error) {
	return p.refusal, p.checkErr
}

// Open fails only for the page of an operation, not for the choice of a source.
func (p *pages) Open(_ context.Context, ref client.PageRef) (client.PageView, bool, error) {
	if ref.OperationID != "" && p.openErr != nil {
		return client.PageView{}, false, p.openErr
	}
	return p.view, !p.gone, nil
}

func (p *pages) Send(ctx context.Context, _ client.PageRef, _ session.Original, note func(client.PageTurn) error) (client.PageAnswer, error) {
	if p.sendErr != nil && !p.noted {
		return client.PageAnswer{}, p.sendErr
	}
	if err := note(client.PageTurn{URL: shownURL(p.view)}); err != nil {
		return client.PageAnswer{}, err
	}
	p.sends++
	turn := client.PageTurn{UserID: "user-1", URL: shownURL(p.view)}
	if p.correlated != "" {
		turn.URL = p.correlated
	}
	if err := note(turn); err != nil {
		return client.PageAnswer{}, err
	}
	if p.quit != nil {
		p.quit()
		<-ctx.Done()
		return client.PageAnswer{}, ctx.Err()
	}
	if p.sendErr != nil {
		return client.PageAnswer{}, p.sendErr
	}
	if p.lost {
		return client.PageAnswer{}, failed
	}
	if p.after != "" {
		p.view = client.PageView{Current: p.after, Retained: p.after}
	}
	if p.ending != nil {
		p.ending()
	}
	return p.answer, nil
}

func (p *pages) Observe(context.Context, client.PageRef, session.Original, client.PageTurn) (client.PageAnswer, error) {
	p.observes++
	if p.unobserved {
		return client.PageAnswer{}, failed
	}
	return p.answer, nil
}

func (p *pages) Reset(_ context.Context, ref client.PageRef) (bool, error) {
	p.resets = append(p.resets, ref.URL)
	return true, p.resetErr
}

func (p *pages) Dispose(context.Context, client.PageRef) error {
	p.disposed++
	return nil
}

type fence struct {
	raised map[string]bool
	pages  *pages
	fail   bool
	// unheard: the raise happens and its reply is lost.
	unheard bool
}

func (f *fence) Raise(_ context.Context, op, _ string) error {
	if f.fail {
		return failed
	}
	f.raised[op] = true
	if f.unheard {
		return client.ErrAskLost
	}
	if f.pages.moved != "" {
		f.pages.view = client.PageView{Current: f.pages.moved}
	}
	return nil
}

func (f *fence) Lower(_ context.Context, op string) error {
	delete(f.raised, op)
	return nil
}

const (
	conversation = "https://chatgpt.com/c/one"
	elsewhere    = "https://chatgpt.com/c/two"
)

type turns struct {
	t        *testing.T
	traces   *traces
	pages    *pages
	fence    *fence
	kept     *memory
	ask      session.SummaryAsk
	original session.Original
	s        *SummaryTurns
}

func summaryOutput() string {
	content := session.Content{Goal: "goal", NextSafeStep: "next"}
	return string(session.Encode(content.Value()))
}

// answered is the answer of a turn that ended in the summarized conversation.
func answered() client.PageAnswer {
	return client.PageAnswer{
		State: client.PageCompleted, Output: summaryOutput(),
		Turn: client.PageTurn{UserID: "user-1", URL: conversation},
	}
}

func newTurns(t *testing.T, source session.Source) *turns {
	p := &pages{
		view:   client.PageView{Current: conversation, Retained: conversation},
		answer: answered(),
	}
	w := &turns{
		t: t, pages: p, fence: &fence{raised: map[string]bool{}, pages: p},
		traces: &traces{
			attempts: map[string]session.Attempt{}, summaries: map[string]session.Summary{},
			retirements: map[session.Binding]session.Retirement{},
		},
		kept: &memory{checkpoints: map[string]session.Envelope{}},
		ask: session.SummaryAsk{Binding: binding, Epoch: 1, Request: session.Request{
			OperationID: "operation-1", Source: source, SourceBoundary: "boundary-1",
		}},
		original: session.Original{OperationID: "operation-1", Binding: binding, Source: source, SourceBoundary: "boundary-1"},
	}
	w.restart()
	return w
}

// restart forgets what the process held; the stored records and the fence stay.
func (w *turns) restart() {
	w.s = NewSummaryTurns(SummaryDependencies{Traces: w.traces, Checkpoints: w.kept, Pages: w.pages,
		Fence: w.fence, Gate: &sync.Mutex{}})
}

func (w *turns) request() session.SummaryReceipt {
	w.t.Helper()
	receipt, err := w.s.Request(context.Background(), w.ask, w.original)
	if err != nil {
		w.t.Fatal(err)
	}
	return receipt
}

func (w *turns) observe() session.SummaryReceipt {
	w.t.Helper()
	receipt, err := w.s.Observe(context.Background(), w.ask, w.original)
	if err != nil {
		w.t.Fatal(err)
	}
	return receipt
}

// want states the receipt, how many prompts left and whether the fence stands.
func (w *turns) want(receipt session.SummaryReceipt, outcome session.Outcome, code string, sends int, raised bool) {
	w.t.Helper()
	if receipt.Outcome != outcome || receipt.Code != code || w.pages.sends != sends || w.fence.raised["operation-1"] != raised {
		w.t.Fatalf("got %s %q sends %d raised %v, want %s %q %d %v", receipt.Outcome, receipt.Code,
			w.pages.sends, w.fence.raised["operation-1"], outcome, code, sends, raised)
	}
}

// waiting is a fence whose raise lasts as long as its caller does.
type waiting struct {
	*fence
	asked chan struct{}
}

func (w waiting) Raise(ctx context.Context, _, _ string) error {
	w.asked <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

// A close ends a raise that waits: before the send nothing left, and after it
// nothing is concluded about the summary.
func TestACloseEndsAWaitForTheFence(t *testing.T) {
	ended := func(t *testing.T, w *turns, call func(context.Context) (session.SummaryReceipt, error)) session.SummaryReceipt {
		t.Helper()
		held := waiting{w.fence, make(chan struct{}, 1)}
		w.s = NewSummaryTurns(SummaryDependencies{Traces: w.traces, Pages: w.pages, Fence: held, Gate: &sync.Mutex{}})
		open, shut := context.WithCancel(context.Background())
		answered := make(chan session.SummaryReceipt, 1)
		go func() {
			receipt, err := call(open)
			if err != nil {
				t.Error(err)
			}
			answered <- receipt
		}()
		<-held.asked
		shut()
		select {
		case receipt := <-answered:
			return receipt
		case <-time.After(5 * time.Second):
			t.Fatal("the close did not end the wait")
			return session.SummaryReceipt{}
		}
	}
	t.Run("before the send", func(t *testing.T) {
		w := newTurns(t, session.CanonicalHistory)
		receipt := ended(t, w, func(ctx context.Context) (session.SummaryReceipt, error) {
			return w.s.Request(ctx, w.ask, w.original)
		})
		if receipt.Outcome != session.ReceiptNotSubmitted || receipt.Code != summaryFenceAbsent || w.pages.sends != 0 || len(w.traces.attempts) != 0 {
			t.Fatal(receipt, w.pages.sends, w.traces.attempts)
		}
	})
	t.Run("observing a send", func(t *testing.T) {
		w := newTurns(t, session.CanonicalHistory)
		w.pages.answer.State = client.PageUnknown
		w.request()
		receipt := ended(t, w, func(ctx context.Context) (session.SummaryReceipt, error) {
			return w.s.Observe(ctx, w.ask, w.original)
		})
		if receipt.Outcome != session.ReceiptUnknown || len(w.traces.attempts) != 1 {
			t.Fatal(receipt, w.traces.attempts)
		}
	})
}

func TestSummaryTurns(t *testing.T) {
	cases := map[string]func(*testing.T){
		"sends once, keeps the summary and lowers the fence": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			first := w.request()
			w.want(first, session.ReceiptCompleted, "", 1, false)
			if len(w.traces.attempts) != 0 || first.SourceCursor != sourceCursor(conversation) ||
				!strings.HasPrefix(first.ProviderOperationID, "summary-") || len(first.ProviderOperationID) != 48 {
				t.Fatal(first)
			}
			w.restart()
			w.want(w.request(), session.ReceiptCompleted, "", 1, false)
		},
		"a lost answer keeps the fence and no later call sends again": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.pages.lost, w.pages.unobserved = true, true
			w.want(w.request(), session.ReceiptUnknown, unresolved, 1, true)
			w.want(w.request(), session.ReceiptUnknown, unresolved, 1, true)
			w.restart()
			w.want(w.request(), session.ReceiptUnknown, unresolved, 1, true)
			w.want(w.observe(), session.ReceiptUnknown, unresolved, 1, true)
			if w.traces.attempts["operation-1"].Phase == session.Prepared {
				t.Fatal("the attempt says nothing left")
			}
		},
		"an unknown turn keeps the fence until its correlated answer is read": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.pages.answer = client.PageAnswer{State: client.PageUnknown, Turn: client.PageTurn{UserID: "user-1"}}
			w.want(w.request(), session.ReceiptUnknown, unresolved, 1, true)
			if a := w.traces.attempts["operation-1"]; a.Phase != session.SentUnknown || stated(a.TurnUserID) != "user-1" {
				t.Fatal(a)
			}
			w.restart()
			w.want(w.observe(), session.ReceiptUnknown, unresolved, 1, true)
			w.pages.answer = answered()
			w.want(w.observe(), session.ReceiptCompleted, "", 1, false)
			if w.pages.observes != 2 {
				t.Fatal(w.pages.observes)
			}
		},
		"a close during a turn ends the wait and keeps it open": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			ctx, cancel := context.WithCancel(context.Background())
			w.pages.quit = cancel
			receipt, err := w.s.Request(ctx, w.ask, w.original)
			if err != nil {
				t.Fatal(err)
			}
			w.want(receipt, session.ReceiptUnknown, unresolved, 1, true)
			if w.traces.attempts["operation-1"].Phase != session.PossibleSend {
				t.Fatal(w.traces.attempts)
			}
		},
		"a usage limit after the send stays unknown": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.pages.answer = client.PageAnswer{State: client.PageUnknown, Code: "CHATGPT_USAGE_LIMITED"}
			w.want(w.request(), session.ReceiptUnknown, summaryUsageLimited, 1, true)
		},
		"nothing leaves when the possible send cannot be recorded": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.traces.fail = "put possible_send"
			w.want(w.request(), session.ReceiptUnknown, unresolved, 0, true)
			w.traces.fail = ""
			// The record still says nothing left. The fence waits for the
			// restart to reconcile it, as the TypeScript driver's did.
			w.want(w.request(), session.ReceiptNotSubmitted, summaryNotSubmitted, 0, true)
		},
		"a prepared attempt was never sent": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.traces.attempts["operation-1"] = session.Attempt{OperationID: "operation-1", Binding: binding, Phase: session.Prepared}
			w.want(w.request(), session.ReceiptNotSubmitted, summaryNotSubmitted, 0, false)
			if len(w.traces.attempts) != 0 {
				t.Fatal(w.traces.attempts)
			}
		},
		"a turn refused before the submit is taken back with its page": func(t *testing.T) {
			for state, code := range map[client.PageState]string{
				client.PageNotSubmitted: "CHATGPT_USAGE_LIMITED", client.PageSignedOut: summarySignIn,
			} {
				w := newTurns(t, session.CanonicalHistory)
				w.pages.answer = client.PageAnswer{State: state, Code: "CHATGPT_USAGE_LIMITED"}
				w.want(w.request(), session.ReceiptNotSubmitted, code, 1, false)
				if len(w.traces.attempts) != 0 || w.pages.disposed != 1 {
					t.Fatal(w.traces.attempts, w.pages.disposed)
				}
			}
		},
		"nothing is sent without a prompt, a page, a record or a fence": func(t *testing.T) {
			for code, arranged := range map[string]struct {
				outcome session.Outcome
				arrange func(*turns)
			}{
				// Only the check refuses; a page or a record that is not there
				// now may be there for the next request.
				"HOST_CHECKPOINT_INVALID": {session.ReceiptBlocked, func(w *turns) { w.pages.refusal = "HOST_CHECKPOINT_INVALID" }},
				summarySourceAbsent:       {session.ReceiptNotSubmitted, func(w *turns) { w.pages.gone = true }},
				summaryStoreFailed:        {session.ReceiptNotSubmitted, func(w *turns) { w.traces.fail = "put prepared" }},
			} {
				w := newTurns(t, session.RetainedAgent)
				arranged.arrange(w)
				w.want(w.request(), arranged.outcome, code, 0, false)
				if len(w.traces.attempts) != 0 {
					t.Fatal(code, w.traces.attempts)
				}
			}
		},
		"a page that moved gets no prompt": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.pages.moved = "https://chatgpt.com/c/two"
			w.want(w.request(), session.ReceiptNotSubmitted, summarySourceMoved, 0, false)
		},
		"a source that does not fit its request is refused": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.original.SourceBoundary = "other"
			w.want(w.request(), session.ReceiptBlocked, summaryCapability, 0, false)
			w.want(w.observe(), session.ReceiptBlocked, summaryCapability, 0, false)
		},
		"output that is no checkpoint blocks once the turn is over": func(t *testing.T) {
			for _, output := range []string{"not json", "{}"} {
				w := newTurns(t, session.CanonicalHistory)
				w.pages.answer.Output = output
				// The attempt and its fence wait for the blocked result to be
				// stored.
				w.want(w.request(), session.ReceiptBlocked, "CHECKPOINT_CONTENT_INVALID", 1, true)
				if w.pages.disposed != 1 || len(w.traces.attempts) != 1 {
					t.Fatal("the owned page stayed or the attempt left", w.pages.disposed, w.traces.attempts)
				}
				// An attempt the store still holds keeps its fence.
				w.traces.fail = "deleteAttempt"
				if err := w.s.Conclude(bg, w.ask); err == nil || !w.fence.raised["operation-1"] {
					t.Fatal("the fence fell before the attempt did", err, w.fence.raised)
				}
				w.traces.fail = ""
				if err := w.s.Conclude(bg, w.ask); err != nil || len(w.traces.attempts) != 0 || len(w.fence.raised) != 0 {
					t.Fatal(err, w.traces.attempts, w.fence.raised)
				}
			}
		},
		"a summary without a conversation has no cursor": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.pages.view, w.pages.answer.Turn.URL = client.PageView{}, ""
			w.want(w.request(), session.ReceiptBlocked, summaryCursorMissing, 1, true)
		},
		"a summary stays with its conversation when the page moves on": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.pages.after = elsewhere
			receipt := w.request()
			w.want(receipt, session.ReceiptCompleted, "", 1, false)
			if receipt.SourceCursor != sourceCursor(conversation) || w.traces.summaries["operation-1"].SourceCursor != sourceCursor(conversation) {
				t.Fatal("the summary went to another conversation", receipt.SourceCursor)
			}
		},
		"a turn that is not the recorded one stays open, also after a restart": func(t *testing.T) {
			for name, move := range map[string]func(*client.PageTurn){
				"another conversation": func(turn *client.PageTurn) { turn.URL = elsewhere },
				"no conversation":      func(turn *client.PageTurn) { turn.URL = "" },
				"another message":      func(turn *client.PageTurn) { turn.UserID = "user-2" },
			} {
				w := newTurns(t, session.RetainedAgent)
				move(&w.pages.answer.Turn)
				for range 2 {
					w.want(w.request(), session.ReceiptUnknown, unresolved, 1, true)
					w.restart()
					w.want(w.observe(), session.ReceiptUnknown, unresolved, 1, true)
				}
				attempt := w.traces.attempts["operation-1"]
				if len(w.traces.summaries) != 0 || stated(attempt.ConversationURL) != conversation || stated(attempt.TurnUserID) != "user-1" || len(w.pages.resets) != 0 {
					t.Fatal(name, w.traces.summaries, attempt, w.pages.resets)
				}
				// Read again where it was sent, it completes.
				w.pages.answer = answered()
				w.want(w.observe(), session.ReceiptCompleted, "", 1, false)
			}
		},
		"a summary that could not be kept is answered from memory": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.traces.fail = "putSummary"
			w.want(w.request(), session.ReceiptCompleted, "", 1, false)
			w.traces.fail = ""
			w.want(w.observe(), session.ReceiptCompleted, "", 1, false)
			if len(w.traces.summaries) != 1 || w.pages.observes != 0 {
				t.Fatal(w.traces.summaries, w.pages.observes)
			}
		},
		"takes the retained page only when it holds a conversation": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			for want, view := range map[session.Source]client.PageView{
				session.RetainedAgent: {Retained: conversation}, session.CanonicalHistory: {},
			} {
				w.pages.view = view
				got, err := w.s.Select(context.Background(), binding, "", nil)
				if err != nil || got != want {
					t.Fatal(got, err)
				}
			}
		},
	}
	for name, run := range cases {
		t.Run(name, run)
	}
}

// A lost reply is no refusal: through the host's request and a restart, an ask
// that proves nothing was typed leaves the thread ready, and any other leaves
// the summary unknown under its fence.
func TestSummaryAsksWithoutAnAnswer(t *testing.T) {
	type outcome struct {
		code   Code
		phase  session.Phase
		raised int
		sends  int // in all, after the restart compacted again
	}
	unsentThen := outcome{CheckpointNotFound, session.Active, 0, 1}
	cases := map[string]struct {
		arrange func(*turns)
		want    outcome
	}{
		"the check":                 {func(w *turns) { w.pages.checkErr = client.ErrAskLost }, unsentThen},
		"the page":                  {func(w *turns) { w.pages.openErr = client.ErrAskLost }, unsentThen},
		"the raise of the fence":    {func(w *turns) { w.fence.unheard = true }, unsentThen},
		"a submit never taken":      {func(w *turns) { w.pages.sendErr = client.ErrAskUntaken }, unsentThen},
		"a submit taken and lost":   {func(w *turns) { w.pages.sendErr = client.ErrAskLost }, outcome{SummaryUnknown, session.OutcomeUnknown, 1, 0}},
		"a submit lost once noted":  {func(w *turns) { w.pages.sendErr, w.pages.noted = client.ErrAskLost, true }, outcome{SummaryUnknown, session.OutcomeUnknown, 1, 1}},
		"an untaken one once noted": {func(w *turns) { w.pages.sendErr, w.pages.noted = client.ErrAskUntaken, true }, outcome{SummaryUnknown, session.OutcomeUnknown, 1, 1}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w, host := newTurns(t, session.RetainedAgent), build(t)
			start := func() *Continuity {
				w.restart()
				product, err := NewContinuity(ContinuityDependencies{
					Owner: "owner-1", Profile: "profile-1", Store: host.store, Engine: w.s,
					Codec: host.engine, Clock: newOutside(), IDs: host.ids, Gate: &sync.Mutex{},
				})
				if err != nil {
					t.Fatal(err)
				}
				return product
			}
			c.arrange(w)
			_, err := start().Replace(bg, compaction("turn-1"))
			refused(t, err, c.want.code)
			if got := host.current(); got.Phase != c.want.phase || len(w.fence.raised) != c.want.raised {
				t.Fatal(got.Phase, w.fence.raised)
			}

			w.pages.checkErr, w.pages.openErr, w.pages.sendErr, w.fence.unheard = nil, nil, nil, false
			_, err = start().Replace(bg, compaction("turn-1"))
			if c.want.code == CheckpointNotFound {
				if err != nil || len(w.fence.raised) != 0 {
					t.Fatal(err, w.fence.raised)
				}
			} else {
				refused(t, err, SummaryUnknown)
			}
			if w.pages.sends != c.want.sends {
				t.Fatal(w.pages.sends)
			}
		})
	}
}

// Observing a request of which nothing left clears all that its ask holds, so a
// later ask sends it.
func TestObservingAnUnsentAskLeavesNothingHeld(t *testing.T) {
	for name, recorded := range map[string]bool{"an attempt still prepared": true, "no attempt": false} {
		t.Run(name, func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.s.dispatched[keyOf(binding, "operation-1")] = true
			w.fence.raised["operation-1"] = true
			if recorded {
				w.traces.attempts["operation-1"] = session.Attempt{
					OperationID: "operation-1", Binding: binding, Source: session.RetainedAgent,
					SourceBoundary: "boundary-1", Phase: session.Prepared,
				}
			}
			w.want(w.observe(), session.ReceiptNotSubmitted, summaryNotSubmitted, 0, false)
			if got := w.request(); got.Outcome != session.ReceiptCompleted || w.pages.sends != 1 {
				t.Fatal(got, w.pages.sends)
			}
		})
	}
}

// A note that differs from what was granted leaves the summary unknown: the
// send it was granted for may run, and nothing of the other turn is stored.
func TestASendNoteThatContradictsTheGrantedOne(t *testing.T) {
	granted := session.Attempt{
		Phase: session.PossibleSend, ConversationURL: text(conversation),
		TurnUserID: text("user-1"), TurnAssistantID: text("assistant-1"),
	}
	for name, turn := range map[string]client.PageTurn{
		"another conversation": {URL: elsewhere},
		"no conversation":      {},
		"another user turn":    {URL: conversation, UserID: "user-2"},
		"another answer":       {URL: conversation, AssistantID: "assistant-2"},
	} {
		if admits(granted, turn) {
			t.Error("admitted", name)
		}
	}
	fresh := session.Attempt{Phase: session.Prepared}
	if !admits(fresh, client.PageTurn{}) || !admits(fresh, client.PageTurn{URL: conversation}) ||
		!admits(granted, client.PageTurn{URL: conversation, UserID: "user-1"}) {
		t.Error("refused what agrees")
	}

	w := newTurns(t, session.RetainedAgent)
	w.pages.correlated = elsewhere
	w.want(w.request(), session.ReceiptUnknown, unresolved, 1, true)
	attempt := w.traces.attempts["operation-1"]
	if stated(attempt.ConversationURL) != conversation || attempt.TurnUserID != nil {
		t.Fatal(attempt)
	}
}

// A store that cannot be read says nothing of a completed turn: nothing
// terminal is stored, and once it reads again the turn is observed, never sent
// again.
func TestASummaryReadFailureIsNoDisagreement(t *testing.T) {
	w, host := newTurns(t, session.RetainedAgent), build(t)
	start := func() *Continuity {
		w.restart()
		product, err := NewContinuity(ContinuityDependencies{
			Owner: "owner-1", Profile: "profile-1", Store: host.store, Engine: w.s,
			Codec: host.engine, Clock: newOutside(), IDs: host.ids, Gate: &sync.Mutex{},
		})
		if err != nil {
			t.Fatal(err)
		}
		return product
	}
	// The read at completion fails, and then the one the first restart makes.
	w.pages.ending = func() { w.traces.fail = "attempt" }
	for range 2 {
		_, err := start().Replace(bg, compaction("turn-1"))
		refused(t, err, StateFailed)
		if got := host.current(); got.Phase != session.CheckpointRequested || len(w.fence.raised) != 1 || len(w.traces.attempts) != 1 {
			t.Fatal(got.Phase, w.fence.raised, w.traces.attempts)
		}
	}

	w.traces.fail, w.pages.ending = "", nil
	if _, err := start().Replace(bg, compaction("turn-1")); err != nil {
		t.Fatal(err)
	}
	if w.pages.sends != 1 || w.pages.observes != 1 || len(w.fence.raised) != 0 {
		t.Fatal(w.pages.sends, w.pages.observes, w.fence.raised)
	}
}

func TestSummaryRetirement(t *testing.T) {
	retire := func(w *turns) session.Receipt {
		w.t.Helper()
		receipt, err := w.s.Retire(context.Background(),
			session.RetirementAsk{Binding: binding, Epoch: 1, OperationID: "operation-1"}, w.original)
		if err != nil {
			w.t.Fatal(err)
		}
		return receipt
	}
	completed := func(t *testing.T, source session.Source) *turns {
		w := newTurns(t, source)
		w.request()
		return w
	}
	cases := map[string]func(*testing.T){
		"resets the retained page only from the summarized conversation": func(t *testing.T) {
			w := completed(t, session.RetainedAgent)
			if r := retire(w); r.Outcome != session.ReceiptRetired || !slices.Equal(w.pages.resets, []string{conversation}) ||
				len(w.traces.summaries) != 0 || w.traces.retirements[binding].SourceCursor != sourceCursor(conversation) {
				t.Fatal(r, w.pages.resets)
			}
		},
		"never resets the conversation the page moved to as the turn ended": func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.pages.after = elsewhere
			w.request()
			if got := retire(w); got.Outcome != session.ReceiptBlocked || got.Code != retirementSuperseded || len(w.pages.resets) != 0 {
				t.Fatal(got, w.pages.resets)
			}
		},
		"never resets a newer conversation": func(t *testing.T) {
			w := completed(t, session.RetainedAgent)
			w.pages.view = client.PageView{Current: "https://chatgpt.com/c/two"}
			if r := retire(w); r.Code != retirementSuperseded || len(w.pages.resets) != 0 || len(w.traces.summaries) != 1 {
				t.Fatal(r)
			}
		},
		"finishes a committed retirement of an empty page": func(t *testing.T) {
			w := completed(t, session.RetainedAgent)
			w.traces.retirements[binding] = session.Retirement{OperationID: "operation-1", Binding: binding, Epoch: 1, SourceCursor: "c"}
			w.pages.view = client.PageView{}
			// The page is still asked: it answers once the stored address is
			// cleared.
			if r := retire(w); r.Outcome != session.ReceiptRetired || !slices.Equal(w.pages.resets, []string{""}) {
				t.Fatal(r)
			}
		},
		"proves nothing without the retained page or its conversation": func(t *testing.T) {
			for _, arrange := range []func(*turns){
				func(w *turns) { w.pages.gone = true; w.restart() },
				func(w *turns) { w.pages.view = client.PageView{} },
			} {
				w := completed(t, session.RetainedAgent)
				arrange(w)
				if r := retire(w); r.Outcome != session.ReceiptUnknown || r.Code != retirementUnknown || len(w.traces.summaries) != 1 {
					t.Fatal(r)
				}
			}
		},
		"is not retired until the desktop says the address is cleared": func(t *testing.T) {
			// The write may have happened or not: a restart shows either.
			for _, after := range []client.PageView{{}, {Retained: conversation}} {
				w := completed(t, session.RetainedAgent)
				w.pages.resetErr = client.ErrAskLost
				if r := retire(w); r.Outcome != session.ReceiptUnknown || len(w.traces.summaries) != 1 ||
					w.traces.retirements[binding].SourceCursor != sourceCursor(conversation) {
					t.Fatal(r, w.traces.retirements)
				}
				w.restart()
				w.pages.resetErr, w.pages.view, w.pages.resets = nil, after, nil
				if r := retire(w); r.Outcome != session.ReceiptRetired || !slices.Equal(w.pages.resets, []string{after.Retained}) {
					t.Fatal(r, w.pages.resets)
				}
			}
		},
		"does not reset before the proof is durable": func(t *testing.T) {
			w := completed(t, session.RetainedAgent)
			w.traces.fail = "putRetirement"
			if r := retire(w); r.Code != retirementStoreFailed || len(w.pages.resets) != 0 {
				t.Fatal(r)
			}
		},
		"disposes of the page the operation owns": func(t *testing.T) {
			w := completed(t, session.CanonicalHistory)
			if r := retire(w); r.Outcome != session.ReceiptRetired || w.pages.disposed != 1 || len(w.pages.resets) != 0 {
				t.Fatal(r, w.pages.disposed)
			}
		},
		"refuses a source of another operation": func(t *testing.T) {
			w := completed(t, session.RetainedAgent)
			w.original.OperationID = "other"
			if r := retire(w); r.Code != summaryMismatch {
				t.Fatal(r)
			}
		},
	}
	for name, run := range cases {
		t.Run(name, run)
	}
}

// A checkpoint the store cannot read says nothing of what the host brought
// back: nothing is stored of the turn, its attempt and fence stay, and it is
// observed again, never sent again.
func TestASummaryOverAnUnreadableCheckpointIsObservedLater(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		w := newTurns(t, session.RetainedAgent)
		w.original.History = broughtHistory()
		w.kept.checkpoints[binding.TaskID+"/checkpoint-earlier"] = earlierCheckpoint("receipt-kept")
		w.pages.answer.Carried = earlierCheckpoint("receipt-brought").Value()
		w.kept.fail = "checkpoint"
		_, err := w.s.Request(context.Background(), w.ask, w.original)
		if !errors.Is(err, client.ErrSummaryUnread) || len(w.traces.summaries) != 0 || len(w.traces.attempts) != 1 ||
			!w.fence.raised["operation-1"] || w.pages.disposed != 0 {
			t.Fatal(restarted, err, w.traces.summaries, w.traces.attempts, w.fence.raised, w.pages.disposed)
		}
		if restarted {
			w.restart()
		}
		w.kept.fail = ""
		w.want(w.observe(), session.ReceiptCompleted, "", 1, false)
		content := w.traces.summaries["operation-1"].Content
		if w.pages.observes != 1 || content.CompletedWork[0].EvidenceRefs[0] != "receipt-kept" {
			t.Fatal(restarted, w.pages.observes, content)
		}
	}
}

func earlierCheckpoint(receipt string) session.Envelope {
	return session.Envelope{
		SchemaVersion: 1, CheckpointID: "checkpoint-earlier", OperationID: "operation-0",
		ProviderOperationID: "provider-0", Binding: binding, Epoch: 1, Source: session.CanonicalHistory,
		SourceBoundary: "boundary-0", SourceCursor: "cursor-0", CreatedAt: 1,
		Provider: session.Provider{ProfileID: binding.ProviderProfileID, ModelID: binding.ModelID, Mode: binding.Mode},
		Content: session.Content{Goal: "goal", NextSafeStep: "next",
			CompletedWork: []session.Evidence{{Description: "sent by " + receipt, EvidenceRefs: []string{receipt}}}},
	}
}

// markerOf is the item a history carries a checkpoint in.
func markerOf(checkpoint session.Envelope) session.Object {
	sealed := base64.RawURLEncoding.EncodeToString(session.Encode(checkpoint.Value()))
	return session.Object{{Name: "type", Value: "compaction"},
		{Name: "encrypted_content", Value: "farol-checkpoint-v1:" + sealed}}
}

// broughtHistory holds the earlier checkpoint and one tool call with no result.
func broughtHistory() []any {
	return []any{markerOf(earlierCheckpoint("receipt-brought")),
		session.Object{{Name: "type", Value: "function_call"}, {Name: "call_id", Value: "write-1"},
			{Name: "name", Value: "exec"}}}
}

// The summary's own claims never decide what is proven: the stored history
// does, with the checkpoint it brings, as that checkpoint is stored.
func TestSummaryIsReconciledWithWhatTheHistoryProves(t *testing.T) {
	earlier, history := earlierCheckpoint, broughtHistory()
	for name, c := range map[string]struct {
		stored bool
		carry  string
	}{
		"the checkpoint the history brought":    {carry: "receipt-brought"},
		"the store's record of that checkpoint": {stored: true, carry: "receipt-kept"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTurns(t, session.RetainedAgent)
			w.original.History = history
			if c.stored {
				w.kept.checkpoints[binding.TaskID+"/checkpoint-earlier"] = earlier("receipt-kept")
			}
			w.pages.answer.Carried = earlier("receipt-brought").Value()
			w.want(w.request(), session.ReceiptCompleted, "", 1, false)
			content := w.traces.summaries["operation-1"].Content
			if len(content.UnknownOutcomes) != 1 || content.UnknownOutcomes[0].OperationRef != "write-1" ||
				len(content.CompletedWork) != 1 || content.CompletedWork[0].EvidenceRefs[0] != c.carry {
				t.Fatalf("%+v", content)
			}
		})
	}

	w := newTurns(t, session.RetainedAgent)
	w.pages.answer.Carried = session.Object{{Name: "schemaVersion", Value: float64(1)}}
	w.want(w.request(), session.ReceiptBlocked, "SUMMARY_CHECKPOINT_REFUSED", 1, true)
}

// A history that names no checkpoint carries none, as the desktop's own reading
// of it had it: what came with the answer proves nothing.
func TestAHistoryThatNamesNoCheckpointCarriesNone(t *testing.T) {
	w := newTurns(t, session.RetainedAgent)
	w.original.History = broughtHistory()[1:]
	w.kept.checkpoints[binding.TaskID+"/checkpoint-earlier"] = earlierCheckpoint("receipt-kept")
	w.pages.answer.Carried = earlierCheckpoint("receipt-brought").Value()
	w.want(w.request(), session.ReceiptCompleted, "", 1, false)
	content := w.traces.summaries["operation-1"].Content
	if len(content.CompletedWork) != 0 || len(content.UnknownOutcomes) != 1 {
		t.Fatalf("%+v", content)
	}
}

func TestAForeignCheckpointBroughtWithAnAnswerIsRefused(t *testing.T) {
	foreign := earlierCheckpoint("receipt-brought")
	foreign.Binding.HostThreadID = "thread-other"
	unnamed := earlierCheckpoint("receipt-brought")
	unnamed.CheckpointID = "checkpoint-unnamed"
	for name, brought := range map[string]session.Envelope{
		"bound elsewhere": foreign,
		"not named":       unnamed,
	} {
		w := newTurns(t, session.RetainedAgent)
		w.original.History = broughtHistory()
		w.pages.answer.Carried = brought.Value()
		w.want(w.request(), session.ReceiptBlocked, "SUMMARY_CHECKPOINT_REFUSED", 1, true)
		if len(w.traces.summaries) != 0 {
			t.Fatal(name, w.traces.summaries)
		}
	}
}

// A completed turn whose brought checkpoint is refused is over: the compaction
// is stored blocked, then its attempt and fence go, in that run or in the next
// start where the cleanup failed.
func TestARefusedBroughtCheckpointEndsItsTurn(t *testing.T) {
	foreign := earlierCheckpoint("receipt-brought")
	foreign.Binding.HostThreadID = "thread-other"
	unprovided := earlierCheckpoint("receipt-brought")
	unprovided.Provider.ModelID = "model-other"
	const code = "SUMMARY_CHECKPOINT_REFUSED"
	for name, brought := range map[string]any{
		"unreadable":       session.Object{{Name: "schemaVersion", Value: float64(1)}},
		"bound elsewhere":  foreign.Value(),
		"of another model": unprovided.Value(),
	} {
		for _, failing := range []string{"", "deleteAttempt"} {
			w, host := newTurns(t, session.RetainedAgent), build(t)
			w.pages.answer.Carried = brought
			w.traces.fail = failing
			product, err := NewContinuity(ContinuityDependencies{
				Owner: "owner-1", Profile: "profile-1", Store: host.store, Engine: w.s,
				Codec: host.engine, Clock: newOutside(), IDs: host.ids, Gate: &sync.Mutex{},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = product.Replace(bg, compaction("turn-1"))
			current := host.current()
			if current.Phase != session.Blocked || current.BlockedCode == nil || *current.BlockedCode != code {
				t.Fatal(name, current.Phase, current.BlockedCode)
			}
			if failing != "" {
				if len(w.traces.attempts) != 1 || len(w.fence.raised) != 1 {
					t.Fatal(name, w.traces.attempts, w.fence.raised)
				}
				// The next start reads the attempt it left and concludes it.
				w.traces.fail = ""
				w.restart()
				var attempts []session.Attempt
				for _, attempt := range w.traces.attempts {
					attempts = append(attempts, attempt)
				}
				f := &fences{}
				result, err := Recover(bg, RecoverDependencies{
					Tasks: stored{tasks: []session.TaskBinding{{Readable: true, Binding: current.Binding}}, attempts: attempts},
					Store: host.store, Engine: w.s, Fence: f,
				}, RecoverCommand{})
				if err != nil || result.Unresolved != 0 || len(f.reconciled) != 1 || len(f.reconciled[0]) != 0 {
					t.Fatal(name, result, err, f.reconciled)
				}
			}
			if len(w.traces.attempts) != 0 || failing == "" && len(w.fence.raised) != 0 {
				t.Fatal(name, failing, w.traces.attempts, w.fence.raised)
			}
		}
	}
}

// The desktop's check sees no turn. Whatever it refuses with, the attempt of a
// prompt that may have left and its fence stay, through the next start too.
func TestARefusedCheckEndsNoTurn(t *testing.T) {
	const own = "SUMMARY_CHECK_REFUSED"
	// What the check answers, and what is stored for it: a code that says a
	// turn is over is not taken from the check.
	codes := map[string]string{
		"CHECKPOINT_CONTENT_INVALID": own, "CHECKPOINT_CONTENT_OVERSIZED": own,
		"CHECKPOINT_QUESTIONS_OVERFLOW": own, "SUMMARY_CHECKPOINT_REFUSED": own,
		"SUMMARY_SOURCE_CURSOR_MISSING": own, "CONTEXT_SUMMARY_CLEANUP_FAILED": own,
	}
	for _, code := range []session.Code{session.EnvelopeInvalid, session.ProviderMismatch,
		session.SummarizerMismatch, session.BindingMismatch, session.SourceMismatch} {
		codes[code.Error()] = code.Error()
	}
	for code, kept := range codes {
		w, host := newTurns(t, session.RetainedAgent), build(t)
		replace := func() {
			product, err := NewContinuity(ContinuityDependencies{
				Owner: "owner-1", Profile: "profile-1", Store: host.store, Engine: w.s,
				Codec: host.engine, Clock: newOutside(), IDs: host.ids, Gate: &sync.Mutex{},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = product.Replace(bg, compaction("turn-1"))
		}
		w.pages.lost = true
		replace()
		if w.pages.sends != 1 || len(w.traces.attempts) != 1 || len(w.fence.raised) != 1 {
			t.Fatal(code, w.pages.sends, w.traces.attempts, w.fence.raised)
		}
		// As a process that ended before it stored what came of the send left
		// the session: the next one observes.
		left := host.current()
		left.Phase, left.BlockedCode = session.CheckpointRequested, nil
		host.store.sessions[left.Binding] = left
		w.restart()
		w.pages.refusal = code
		replace()
		current := host.current()
		if current.Phase != session.Blocked || current.BlockedCode == nil || *current.BlockedCode != kept {
			t.Fatal(code, current.Phase, current.BlockedCode)
		}
		if len(w.traces.attempts) != 1 || len(w.fence.raised) != 1 {
			t.Fatal(code, "concluded", w.traces.attempts, w.fence.raised)
		}
		w.restart()
		var attempts []session.Attempt
		for _, attempt := range w.traces.attempts {
			attempts = append(attempts, attempt)
		}
		f := &fences{}
		result, err := Recover(bg, RecoverDependencies{
			Tasks: stored{tasks: []session.TaskBinding{{Readable: true, Binding: current.Binding}}, attempts: attempts},
			Store: host.store, Engine: w.s, Fence: f,
		}, RecoverCommand{})
		if err != nil || result.Unresolved != 1 || len(w.traces.attempts) != 1 {
			t.Fatal(code, result, err, w.traces.attempts)
		}

		// The check of a request of which nothing left answers the same.
		first := newTurns(t, session.RetainedAgent)
		first.pages.refusal = code
		first.want(first.request(), session.ReceiptBlocked, kept, 0, false)
	}
}
