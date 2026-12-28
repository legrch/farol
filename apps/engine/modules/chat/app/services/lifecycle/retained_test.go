package lifecycle

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
)

// Injected read witnesses exercise the real lifecycle/journal/Send path. These
// tests do not qualify native retained storage or an actual provider restart.
type retainedWitnessFixture struct {
	view      capability.HistoryPredecessorView
	withdrawn atomic.Bool
	fault     string
}

func (w *retainedWitnessFixture) WithCurrent(ctx context.Context, f func(capability.HistoryPredecessorView) error) error {
	if w == nil || ctx == nil || ctx.Err() != nil || w.withdrawn.Load() {
		return Unavailable
	}
	if w.fault == "missing-callback" {
		return nil
	}
	err := f(w.view)
	if w.fault == "twice" {
		_ = f(w.view)
	}
	if w.withdrawn.Load() || w.fault == "late-failure" {
		return Unavailable
	}
	return err
}

func retainedFixture() *retainedWitnessFixture {
	i := input("1")
	old := route("old")
	old.BackendGeneration = "predecessor-backend"
	facts := fixtureFacts(i.Selection)
	return &retainedWitnessFixture{view: capability.HistoryPredecessorView{
		Binding: old, ResultID: "old-result", ProviderConversationID: "fixture-conversation", ProviderUserTurnID: "old-user", ProviderReplyID: "old-reply",
		Requested: i.Selection, Observed: facts, Evidence: selection.Evidence{Requested: i.Selection, Observed: facts},
		CurrentScope: capability.HistoryReadScope{ProfileID: i.Binding.ProfileID, BackendGeneration: i.Binding.BackendGeneration, OwnerID: i.Binding.OwnerID},
	}}
}

func retainedGuard(ctx context.Context, c capability.SendCurrent) error {
	return c.WithCurrent(ctx, func(turn.TurnBinding) error { return nil })
}

// refusingWitness refuses one numbered read and answers every other.
type refusingWitness struct {
	*retainedWitnessFixture
	reads, refuse int
	before        func()
}

func (w *refusingWitness) WithCurrent(ctx context.Context, f func(capability.HistoryPredecessorView) error) error {
	if w.reads++; w.reads == w.refuse {
		if w.before != nil {
			w.before()
		}
		return Unavailable
	}
	return w.retainedWitnessFixture.WithCurrent(ctx, f)
}

// The retained check between admission and queueing can fail while a later
// replay passes it; the turn is still not queued, so the answer must not change.
func TestRetainedContinuationReplayKeepsTheRefusedCheck(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx, i := context.Background(), input("1")
	// The reads before it belong to ContinueConversation and the admission.
	w := &refusingWitness{retainedWitnessFixture: retainedFixture(), refuse: 3}
	c, err := continued(s, ctx, w, i, retainedGuard)
	if c == nil || err != Unavailable || j.count() != 1 {
		t.Fatal("refused check lost its admitted turn", c, err, j.count())
	}
	again, err := continued(s, ctx, w, i, retainedGuard)
	if again != c || err != Unavailable || j.count() != 1 || len(b.prepares) != 0 || len(b.sent) != 0 {
		t.Fatal("replay of an unqueued turn changed its answer", again == c, err, j.count())
	}
}

// A turn another writer queued meanwhile will start, whatever its creator was
// refused: the replay must not report it as unqueued.
func TestRetainedContinuationReplayKeepsAnotherWritersQueueing(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	ctx, i := context.Background(), input("1")
	w := &refusingWitness{retainedWitnessFixture: retainedFixture(), refuse: 3}
	w.before = func() { applyOK(t, s, s.handles[i.Binding.OperationID], Change{Action: Enqueue}) }
	c, err := continued(s, ctx, w, i, retainedGuard)
	if c == nil || err != Unavailable || j.count() != 2 {
		t.Fatal("creator lost its own refusal", c, err, j.count())
	}
	if again, err := continued(s, ctx, w, i, retainedGuard); again != c || err != nil || j.count() != 2 {
		t.Fatal("queued turn reported as refused", again == c, err)
	}
}

func TestRetainedContinuationPreservesHistoricalResolution(t *testing.T) {
	for _, change := range []string{"configured", "hash", "translation", "requested-effort", "configured-to-zero", "zero-to-invented", "zero"} {
		t.Run(change, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			i, w := input("1"), retainedFixture()
			configured := selection.ModelResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", Resolved: i.Selection, ConfigSHA256: strings.Repeat("a", 64), TranslationID: "original"}
			original := configured
			if change == "zero" || change == "zero-to-invented" {
				original = selection.ModelResolution{}
			}
			w.view.Evidence.Resolution = original
			w.view.Evidence.ResolutionSource = "configured"
			if original == (selection.ModelResolution{}) {
				w.view.Evidence.ResolutionSource = "unknown"
			}
			i.Resolution = original
			switch change {
			case "hash":
				i.Resolution.ConfigSHA256 = strings.Repeat("b", 64)
			case "translation":
				i.Resolution.TranslationID = "replacement"
			case "requested-effort":
				i.Resolution.RequestedEffort = "high"
			case "configured-to-zero":
				i.Resolution = selection.ModelResolution{}
			case "zero-to-invented":
				i.Resolution = configured
			}
			c, err := continued(s, context.Background(), w, i, retainedGuard)
			if change != "configured" && change != "zero" {
				if !errors.Is(err, Mismatch) || c != nil || j.count() != 0 || len(b.prepares) != 0 || len(b.sent) != 0 {
					t.Fatal("changed historical resolution admitted work", c, err)
				}
				return
			}
			if err != nil || c == nil || j.count() == 0 {
				t.Fatal("exact historical resolution refused", c, err)
			}
			evidence := selectionEvidence(c.handle)
			wantSource := "configured"
			if original == (selection.ModelResolution{}) {
				wantSource = "unknown"
			}
			if evidence.Resolution != original || evidence.ResolutionSource != wantSource || len(b.prepares) != 0 || len(b.sent) != 0 {
				t.Fatal("admission invented resolution evidence or dispatched", evidence)
			}
		})
	}
}

func TestRetainedContinuationUsesNewTurnAndOriginalGuard(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx, i, w := context.Background(), input("1"), retainedFixture()
	i.Prompt = "A new explicit follow-up."
	calls, replacements := 0, 0
	guard := func(ctx context.Context, c capability.SendCurrent) error { calls++; return retainedGuard(ctx, c) }
	c, err := continued(s, ctx, w, i, guard)
	if err != nil || c == nil {
		t.Fatal(err)
	}
	if s.providerOwners[w.view.ProviderConversationID] != i.Binding {
		t.Fatal("claim missing after durable admission")
	}
	writes := j.count()
	replayed, err := continued(s, ctx, retainedFixture(), i, func(ctx context.Context, c capability.SendCurrent) error {
		replacements++
		return retainedGuard(ctx, c)
	})
	if err != nil || replayed != c || j.count() != writes {
		t.Fatal("replay made a replacement", err)
	}
	prepared, err := prepareOn(s, ctx, 100)
	if err != nil || prepared.ConversationID != w.view.ProviderConversationID {
		t.Fatal("saved preparation refused", err)
	}
	b.events = observations("new-user", "new-reply", "new answer")
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || replacements != 0 || len(b.sent) != 1 || b.sent[0].Prompt != i.Prompt || b.verifies[0].PreviousReplyID != "old-reply" || b.verifies[0].PreviousUserTurnID != "old-user" {
		t.Fatal("lost guard, prompt or anchors")
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	r, err := c.Result(ctx)
	if err != nil || r.Text != "new answer" || r.ProviderReplyID != "new-reply" {
		t.Fatal(r, err)
	}
	if err := c.Acknowledge(ctx, r.ResultID); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	next := followInput()
	next.Prompt = "Next current-lifetime turn."
	n, err := followOn(s, ctx, c, next)
	if err != nil {
		t.Fatal("retained root lost Follow", err)
	}
	if _, err = prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err = n.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if len(b.sent) != 2 || calls != 2 || b.sent[1].Prompt != next.Prompt {
		t.Fatal("follow lost original guard")
	}
}

func TestRetainedContinuationRejectsInvalidProvenanceBeforeAdmission(t *testing.T) {
	for _, fault := range []string{"owner", "profile", "backend", "same-backend", "account", "model", "operation", "turn", "result", "cid", "user-anchor", "reply-anchor", "effort-downgrade", "facts", "missing-callback", "twice", "late-failure", "withdrawn", "nil-guard"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			i, w := input("1"), retainedFixture()
			guard := capability.SendAuthorization(retainedGuard)
			switch fault {
			case "owner":
				w.view.CurrentScope.OwnerID = "other"
			case "profile":
				w.view.Binding.ProfileID = "other"
			case "backend":
				w.view.CurrentScope.BackendGeneration = "other"
			case "same-backend":
				w.view.Binding.BackendGeneration = i.Binding.BackendGeneration
			case "account":
				i.Selection.AccountID = "other"
			case "model":
				i.Selection.ModelID = "other"
			case "operation":
				i.Binding.OperationID = w.view.Binding.OperationID
			case "turn":
				i.Binding.TurnID = w.view.Binding.TurnID
			case "result":
				w.view.ResultID = ""
			case "cid":
				w.view.ProviderConversationID = ""
			case "user-anchor":
				w.view.ProviderUserTurnID = ""
			case "reply-anchor":
				w.view.ProviderReplyID = ""
			case "effort-downgrade":
				i.Required.Effort = false
			case "facts":
				w.view.Observed.Model.Value = "other"
			case "withdrawn":
				w.withdrawn.Store(true)
			case "nil-guard":
				guard = nil
			default:
				w.fault = fault
			}
			c, err := continued(s, context.Background(), w, i, guard)
			if err == nil || c != nil || j.count() != 0 || len(b.prepares) != 0 || len(b.sent) != 0 {
				t.Fatal("invalid evidence admitted", c, err)
			}
		})
	}
}

func TestRetainedContinuationBindsProvenanceAndClaimsOneCID(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	ctx, i, w := context.Background(), input("1"), retainedFixture()
	if _, err := continued(s, ctx, w, i, retainedGuard); err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	for _, kind := range []string{"prompt", "provenance", "other-root"} {
		next, proof := i, retainedFixture()
		switch kind {
		case "prompt":
			next.Prompt = "changed"
		case "provenance":
			proof.view.ResultID = "other-result"
		case "other-root":
			next = input("2")
		}
		if c, err := continued(s, ctx, proof, next, retainedGuard); !errors.Is(err, turn.Conflict) || c != nil || j.count() != writes {
			t.Fatal(kind, c, err)
		}
	}
}

func TestRetainedContinuationCannotReplaceCurrentOwnerOrRenewOldWitness(t *testing.T) {
	t.Run("existing-current-owner", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		completedFirst(t, s, b)
		before := j.count()
		if c, err := continued(s, context.Background(), retainedFixture(), input("2"), retainedGuard); !errors.Is(err, turn.Conflict) || c != nil || j.count() != before {
			t.Fatal("existing live CID owner overwritten", c, err)
		}
	})
	t.Run("exact-replay-keeps-withdrawn-witness", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		ctx, w, i := context.Background(), retainedFixture(), input("1")
		c, err := continued(s, ctx, w, i, retainedGuard)
		if err != nil {
			t.Fatal(err)
		}
		w.withdrawn.Store(true)
		before := j.count()
		replayed, err := continued(s, ctx, retainedFixture(), i, retainedGuard)
		if err != nil || replayed != c || j.count() != before {
			t.Fatal("replay replaced source", err)
		}
		if _, err = prepareOn(s, ctx, 100); err == nil || len(b.prepares) != 0 {
			t.Fatal("fresh witness renewed old operation", err)
		}
	})
}

func TestRetainedContinuationSupportsUnavailableHistoricalEffortControl(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	w, i := retainedFixture(), input("1")
	w.view.Observed.Effort = selection.ControlFact{Source: selection.FactUnknown}
	w.view.Evidence.Observed = w.view.Observed
	i.Required.Effort = false
	c, err := continued(s, context.Background(), w, i, retainedGuard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = prepareOn(s, context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	if err = c.Send(context.Background(), 100); err != nil || len(b.sent) != 1 {
		t.Fatal(err)
	}
}

func TestRetainedContinuationConcurrentClaimAndUnknownJournal(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "known", true: "unknown"}[unknown], func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			j.hook = func(w repo.JournalWrite) {
				if w.Entry.Kind == "admit" {
					close(entered)
					<-release
				}
			}
			if unknown {
				j.fault = "nil"
			}
			go func() {
				_, err := continued(s, context.Background(), retainedFixture(), input("1"), retainedGuard)
				done <- err
			}()
			<-entered
			if c, err := continued(s, context.Background(), retainedFixture(), input("2"), retainedGuard); err != Busy || c != nil {
				t.Fatal("parallel claim", c, err)
			}
			close(release)
			err := <-done
			if (err != nil) != unknown {
				t.Fatal(err)
			}
			j.hook = nil
			before := j.count()
			if c, err := continued(s, context.Background(), retainedFixture(), input("2"), retainedGuard); err == nil || c != nil || j.count() != before || len(b.prepares) != 0 {
				t.Fatal("claim replayed", c, err)
			}
			if unknown && (s.pending == nil || s.pending.handle.fixed.OperationID != input("1").Binding.OperationID) {
				t.Fatal("lost original unknown operation")
			}
		})
	}
}

func TestRetainedContinuationWithdrawalAndTailMismatchPreventEffects(t *testing.T) {
	for _, where := range []string{"admit-io", "before-prepare", "prepare-io", "verify", "authorize-wait", "guard-callback", "tail", "freeze"} {
		t.Run(where, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx, w := context.Background(), retainedFixture()
			if where == "admit-io" {
				j.hook = func(v repo.JournalWrite) {
					if v.Entry.Kind == "admit" {
						w.withdrawn.Store(true)
					}
				}
			}
			guard := func(ctx context.Context, c capability.SendCurrent) error {
				if where == "authorize-wait" {
					w.withdrawn.Store(true)
				}
				return c.WithCurrent(ctx, func(turn.TurnBinding) error {
					if where == "guard-callback" {
						w.withdrawn.Store(true)
					}
					return nil
				})
			}
			c, err := continued(s, ctx, w, input("1"), guard)
			if where == "admit-io" {
				if c == nil || err == nil || len(b.prepares) != 0 {
					t.Fatal(c, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if where == "before-prepare" {
				w.withdrawn.Store(true)
			}
			if where == "prepare-io" {
				j.hook = func(v repo.JournalWrite) {
					if v.Entry.Kind == "reserve" {
						w.withdrawn.Store(true)
					}
				}
			}
			_, err = prepareOn(s, ctx, 100)
			if where == "before-prepare" || where == "prepare-io" {
				if err == nil || len(b.prepares) != 0 {
					t.Fatal("prepared after withdrawal", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if where == "verify" {
				b.verifyHook = func(*browser.SendVerification) { w.withdrawn.Store(true) }
			}
			if where == "tail" {
				b.verifyFault = "reply"
			}
			if where == "freeze" {
				if err = freezeOn(s, ctx); err != nil {
					t.Fatal(err)
				}
			}
			err = c.Send(ctx, 100)
			if len(b.sent) != 0 {
				t.Fatal("sent after refusal", err)
			}
		})
	}
}

func TestRetainedContinuationWithdrawalAfterFinalGuardPreventsSend(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx, w := context.Background(), retainedFixture()
	guard := func(ctx context.Context, current capability.SendCurrent) error {
		if err := current.WithCurrent(ctx, func(turn.TurnBinding) error { return nil }); err != nil {
			return err
		}
		// The read lease is withdrawn before the consumer authorizer returns.
		w.withdrawn.Store(true)
		return nil
	}
	c, err := continued(s, ctx, w, input("1"), guard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal("known pre-Send withdrawal failed to settle", err)
	}
	if len(b.sent) != 0 {
		t.Fatal("sent after read withdrawal before authorization returned")
	}
	result, err := c.Result(ctx)
	if err != nil || result == nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
		t.Fatal("known no-Send result lost", result, err)
	}
	if err := c.Send(ctx, 100); err == nil || len(b.sent) != 0 {
		t.Fatal("withdrawn Send was retried", err)
	}
}

func TestRetainedAuthorizationCannotSkipOrLoseCurrentCallback(t *testing.T) {
	for _, kind := range []string{"skip", "account-snapshot-only", "refuse", "late-refusal", "late-nil-callback", "late-nil-context", "late-nil-snapshot-context", "late-witness-failure", "late-witness-missing", "late-snapshot-witness-failure", "late-snapshot-witness-missing", "valid-snapshot"} {
		t.Run(kind, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx, witness := context.Background(), retainedFixture()
			authorize := func(ctx context.Context, current capability.SendCurrent) error {
				if kind == "skip" {
					return nil
				}
				if kind == "account-snapshot-only" {
					_, err := current.AccountSnapshot(ctx)
					return err
				}
				if kind == "refuse" {
					return Unavailable
				}
				inspect := func(turn.TurnBinding) error { return nil }
				if err := current.WithCurrent(ctx, inspect); err != nil {
					return err
				}
				switch kind {
				case "late-nil-callback":
					_ = current.WithCurrent(ctx, nil)
				case "late-nil-context":
					_ = current.WithCurrent(nil, inspect)
				case "late-nil-snapshot-context":
					_, _ = current.AccountSnapshot(nil)
				case "late-witness-failure", "late-witness-missing", "late-snapshot-witness-failure", "late-snapshot-witness-missing":
					witness.fault = "late-failure"
					if strings.HasSuffix(kind, "missing") {
						witness.fault = "missing-callback"
					}
					if strings.HasPrefix(kind, "late-snapshot") {
						_, _ = current.AccountSnapshot(ctx)
					} else {
						_ = current.WithCurrent(ctx, inspect)
					}
					// Malformed fixture behavior must not leave an earlier positive
					// selection alive, even if the final lease check succeeds again.
					witness.fault = ""
				case "valid-snapshot":
					_, err := current.AccountSnapshot(ctx)
					return err
				default:
					_ = current.WithCurrent(ctx, func(turn.TurnBinding) error { return Unavailable })
				}
				return nil // Deliberately ignore the later capability refusal.
			}
			c, err := continued(s, ctx, witness, input("1"), authorize)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = prepareOn(s, ctx, 100); err != nil {
				t.Fatal(err)
			}
			if err = c.Send(ctx, 100); err != nil {
				t.Fatal(err)
			}
			if kind == "valid-snapshot" {
				if len(b.sent) != 1 {
					t.Fatal("valid account snapshot lost final authorization")
				}
				return
			}
			if len(b.sent) != 0 {
				t.Fatal("ignored capability refusal preserved Send authority")
			}
			result, err := c.Result(ctx)
			if err != nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
				t.Fatal("known refusal missing", result, err)
			}
			writes := j.count()
			if err = c.Send(ctx, 100); err == nil || len(b.sent) != 0 || j.count() != writes {
				t.Fatal("refused Send retried", err)
			}
		})
	}
}

// continued keeps the operation's value shape for the cases: a refused queueing
// still owns its conversation.
func continued(s *Service, ctx context.Context, witness capability.HistoryPredecessor, input domainconversation.Input, authorization capability.SendAuthorization) (*Conversation, error) {
	out, err := s.ContinueConversation(ctx, ContinueConversationCommand{Witness: witness, Input: input, Authorization: authorization})
	if out == nil {
		if err == nil {
			panic("no conversation without a refusal")
		}
		return nil, err
	}
	if out.Conversation == nil {
		panic("result without a conversation")
	}
	return out.Conversation, err
}

// A retained continuation hashes version 2: the version 1 fields and the
// predecessor's view.
func TestContinuationDigestInputBytes(t *testing.T) {
	const want = `{"Version":2,"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":3},"Target":{"Required":{"Model":true,"Effort":false,"Mode":false,"Connector":false},"Mode":"owned-saved","ConversationID":"a\u003cb\u003e\u0026c\u2028ж","PreviousUserTurnID":"user","PreviousReplyID":"reply","Selection":{"Provider":"farol","Alias":"chatgpt","AccountID":"account","ModelID":"model","Effort":"low","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"Resolution":{"RequestedAlias":"","RequestedExecutor":"","RequestedEffort":"","RequestedMode":"","Resolved":{"Provider":"","Alias":"","AccountID":"","ModelID":"","Effort":"","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"ConfigSHA256":"","TranslationID":""}},"Prompt":"\u003c\u0026\u003e","Predecessor":{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":3},"ResultID":"result","ProviderConversationID":"conversation","ProviderUserTurnID":"user","ProviderReplyID":"reply","Requested":{"Provider":"farol","Alias":"chatgpt","AccountID":"account","ModelID":"model","Effort":"low","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"Observed":{"Model":{"Value":"","Literal":"","Source":""},"Effort":{"Value":"","Literal":"","Source":""},"Mode":{"Value":"","Literal":"","Source":""},"Connector":{"Value":"","Literal":"","Source":""},"ObservedAtMillis":0},"Evidence":{"Requested":{"Provider":"","Alias":"","AccountID":"","ModelID":"","Effort":"","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"Resolution":{"RequestedAlias":"","RequestedExecutor":"","RequestedEffort":"","RequestedMode":"","Resolved":{"Provider":"","Alias":"","AccountID":"","ModelID":"","Effort":"","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"ConfigSHA256":"","TranslationID":""},"ResolutionSource":"","Admitted":{"Provider":"","Alias":"","AccountID":"","ModelID":"","Effort":"","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"AdmissionSource":"","Observed":{"Model":{"Value":"","Literal":"","Source":""},"Effort":{"Value":"","Literal":"","Source":""},"Mode":{"Value":"","Literal":"","Source":""},"Connector":{"Value":"","Literal":"","Source":""},"ObservedAtMillis":0},"PinnedSource":"","ObservationSource":"","EvidenceID":""},"CurrentScope":{"ProfileID":"","BackendGeneration":"","OwnerID":""}}}`
	d := &capturedIntent{}
	binding, target := goldenIntent()
	s := &Service{deps: Dependencies{IntentDigests: d, Codec: codec.Lifecycle{}}}
	got, err := s.conversationDigest(binding, target, "<&>", &retainedContinuation{view: capability.HistoryPredecessorView{Binding: binding, ResultID: "result", ProviderConversationID: "conversation", ProviderUserTurnID: "user", ProviderReplyID: "reply", Requested: target.Selection}})
	if err != nil || string(d.input) != want || got != digestOfBytes([]byte(want)) {
		t.Fatalf("changed bytes: Continuation %s %v", d.input, err)
	}
}
