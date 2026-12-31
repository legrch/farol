package turn

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func identity(n string) Identity {
	return Identity{ProfileID: "fixture-profile", OwnerID: "fixture-owner", SessionID: "fixture-session", TaskID: "task-" + n, TurnID: "turn-" + n, OperationID: "operation-" + n, Generation: 7}
}

var digest = strings.Repeat("a", 64)

func prepared(t *testing.T) (Turn, Binding) {
	t.Helper()
	turn, err := New(identity("a"), digest)
	if err != nil {
		t.Fatal(err)
	}
	turn, err = turn.wait()
	if err != nil {
		t.Fatal(err)
	}
	r := Reservation{Identity: turn.identity(), Ordinal: 1, Generation: 1, BackendGeneration: "fixture-backend"}
	turn, err = turn.reserve(r)
	if err != nil {
		t.Fatal(err)
	}
	turn, err = turn.Bind(r, Document{ViewID: "view-a", ViewGeneration: 2, DocumentGeneration: 3, ConversationID: "conversation-a"})
	if err != nil {
		t.Fatal(err)
	}
	return turn, turn.binding
}

func running(t *testing.T) (Turn, Binding) {
	t.Helper()
	turn, b := prepared(t)
	turn, err := turn.Dispatch(b)
	if err != nil {
		t.Fatal(err)
	}
	turn, err = turn.Accept(b)
	if err != nil {
		t.Fatal(err)
	}
	return turn, b
}

func TestFixtures(t *testing.T) {
	// All events are synthetic metadata. This proves no DOM/provider or journal IO.
	data, err := os.ReadFile("testdata/lifecycle.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name         string
		Events       []string
		Phase        Phase
		Outcome      Outcome
		Acknowledged bool
		Reusable     bool
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			turn, b := prepared(t)
			for _, event := range f.Events {
				var err error
				switch event {
				case "send":
					turn, err = turn.Dispatch(b)
				case "accepted":
					turn, err = turn.Accept(b)
				case "delta":
					turn, err = turn.Delta(b, 1)
				case "await-owner":
					turn, err = turn.AwaitOwner(b)
				case "resume":
					turn, err = turn.Resume(b)
				case "complete":
					turn, err = turn.Finish(b, Result{ID: "result-a", Outcome: Completed, Code: "COMPLETED"})
				case "refused":
					turn, err = turn.Finish(b, Result{ID: "result-a", Outcome: Refused, Code: "PROVIDER_REFUSED"})
				case "lost-reply":
					turn, err = turn.Finish(b, Result{ID: "result-a", Outcome: UnknownOutcome, Code: "SEND_REPLY_LOST"})
				case "cancel":
					turn, err = turn.Cancel("result-a")
				case "ack":
					turn, err = turn.Acknowledge(turn.identity(), "result-a")
				case "quiescent":
					turn, err = turn.Settle(QuiescenceEvidence{Binding: b, ResultID: "result-a", Sequence: turn.lastSequence + 1, Confirmed: true})
				default:
					t.Fatalf("unknown fixture event %q", event)
				}
				if err != nil {
					t.Fatalf("%s: %v", event, err)
				}
			}
			s := turn.Snapshot()
			if s.Phase != f.Phase || s.Result.Outcome != f.Outcome || s.DeliveryAcknowledged != f.Acknowledged || turn.Reusable() != f.Reusable {
				t.Fatalf("unexpected projection: %+v", s)
			}
		})
	}
}

func TestActivationAcceptanceAndCompletion(t *testing.T) {
	turn, b := prepared(t)
	if _, err := turn.Accept(b); !errors.Is(err, Transition) {
		t.Fatalf("accept before send: %v", err)
	}
	turn, err := turn.Dispatch(b)
	if err != nil {
		t.Fatal(err)
	}
	if turn.accepted || !turn.question.Sent() {
		t.Fatal("send and acceptance collapsed")
	}
	if _, err := turn.Dispatch(b); !errors.Is(err, Transition) {
		t.Fatalf("repeated send: %v", err)
	}
	if _, err := turn.Delta(b, 1); !errors.Is(err, Transition) {
		t.Fatalf("delta before acceptance: %v", err)
	}
	turn, err = turn.Accept(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := turn.Finish(b, Result{ID: "result-a", Outcome: Completed, Code: "COMPLETED"}); !errors.Is(err, NoDelta) {
		t.Fatalf("empty completion: %v", err)
	}
}

func TestExactBindingAndSequence(t *testing.T) {
	turn, b := running(t)
	for _, mutate := range []func(*Binding){
		func(b *Binding) { b.Reservation.Identity.ProfileID = "foreign" },
		func(b *Binding) { b.Reservation.Identity.OwnerID = "foreign" },
		func(b *Binding) { b.Reservation.Identity.SessionID = "foreign" },
		func(b *Binding) { b.Reservation.Identity.TaskID = "foreign" },
		func(b *Binding) { b.Reservation.Identity.TurnID = "foreign" },
		func(b *Binding) { b.Reservation.Identity.OperationID = "foreign" },
		func(b *Binding) { b.Reservation.Identity.Generation++ },
		func(b *Binding) { b.Reservation.Ordinal++ },
		func(b *Binding) { b.Reservation.Generation++ },
		func(b *Binding) { b.Reservation.BackendGeneration = "foreign" },
		func(b *Binding) { b.Document.ViewID = "foreign" },
		func(b *Binding) { b.Document.ViewGeneration++ },
		func(b *Binding) { b.Document.DocumentGeneration++ },
		func(b *Binding) { b.Document.ConversationID = "foreign" },
	} {
		foreign := b
		mutate(&foreign)
		changed, err := turn.Delta(foreign, 1)
		if !errors.Is(err, Correlation) || changed != turn {
			t.Fatalf("foreign event changed turn: %+v %v", foreign, err)
		}
	}
	first, err := turn.Delta(b, 9) // Legacy Turn accepts strictly increasing, not contiguous sequence.
	if err != nil {
		t.Fatal(err)
	}
	for _, seq := range []uint64{0, 8, 9} {
		changed, err := first.Delta(b, seq)
		if !errors.Is(err, Sequence) || changed != first {
			t.Fatalf("sequence %d: %v", seq, err)
		}
	}
	if _, err := first.Delta(b, 10); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerWaitDoesNotResetSend(t *testing.T) {
	turn, b := running(t)
	turn, err := turn.AwaitOwner(b)
	if err != nil {
		t.Fatal(err)
	}
	turn, err = turn.Resume(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := turn.Dispatch(b); !errors.Is(err, Transition) {
		t.Fatalf("owner wait allowed resend: %v", err)
	}
}

func TestKnownResultSurvivesLostDeliveryAndUnknownIsSticky(t *testing.T) {
	turn, b := running(t)
	turn, err := turn.Delta(b, 1)
	if err != nil {
		t.Fatal(err)
	}
	result := Result{ID: "result-a", Outcome: Completed, Code: "COMPLETED"}
	turn, err = turn.Finish(b, result)
	if err != nil {
		t.Fatal(err)
	}
	if turn.phase != ResultReady || turn.acknowledged || turn.Reusable() {
		t.Fatal("completion forged delivery")
	}
	same, err := turn.Finish(b, result)
	if err != nil || same != turn {
		t.Fatal("retained result replay is not idempotent")
	}
	if _, err := turn.Acknowledge(identity("b"), result.ID); !errors.Is(err, Correlation) {
		t.Fatal(err)
	}
	if _, err := turn.Acknowledge(turn.identity(), "foreign"); !errors.Is(err, Correlation) {
		t.Fatal(err)
	}
	if _, err := turn.Finish(b, Result{ID: "different", Outcome: Completed, Code: "COMPLETED"}); !errors.Is(err, Conflict) {
		t.Fatal(err)
	}
	unknown, b := running(t)
	unknown, err = unknown.Finish(b, Result{ID: "unknown-a", Outcome: UnknownOutcome, Code: "SEND_REPLY_LOST"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unknown.Settle(QuiescenceEvidence{Binding: b, ResultID: "unknown-a", Sequence: 1, Confirmed: true}); !errors.Is(err, Unsettled) {
		t.Fatal(err)
	}
	if _, err := unknown.Finish(b, result); !errors.Is(err, Conflict) {
		t.Fatal(err)
	}
	if _, err := unknown.Delta(b, 1); !errors.Is(err, Transition) {
		t.Fatal(err)
	}
	if _, err := unknown.Dispatch(b); !errors.Is(err, Transition) {
		t.Fatal(err)
	}
}

// Only a turn whose message is known not to have left says so of its end.
func TestATurnThatEndedWithoutItsMessageIsUnsent(t *testing.T) {
	queued, err := New(identity("a"), digest)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Snapshot().Unsent() {
		t.Fatal("a turn that goes on has ended")
	}
	if cancelled, err := queued.Cancel("result"); err != nil || !cancelled.Snapshot().Unsent() {
		t.Fatal(cancelled, err)
	}
	for code, unsent := range map[string]bool{NotSent: true, "CODE": false} {
		asked, b := prepared(t)
		asked, err := asked.Dispatch(b)
		if err != nil {
			t.Fatal(err)
		}
		ended, err := asked.Finish(b, Result{ID: "result", Outcome: Failed, Code: code})
		if err != nil || ended.Snapshot().Unsent() != unsent {
			t.Fatal(code, err)
		}
	}
	// What the provider accepted was sent, whatever the result says.
	for _, outcome := range []Outcome{Completed, Refused, UnknownOutcome, Failed} {
		sent, b := running(t)
		sent, err := sent.Delta(b, 1)
		if err != nil {
			t.Fatal(err)
		}
		ended, err := sent.Finish(b, Result{ID: "result", Outcome: outcome, Code: NotSent})
		if err != nil || ended.Snapshot().Unsent() {
			t.Fatal(outcome, err)
		}
	}
}

func TestMetadataHasNoContent(t *testing.T) {
	turn, _ := prepared(t)
	encoded, err := json.Marshal(turn.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for _, secretField := range []string{"prompt", "answer", "cookie", "token", "digest"} {
		if strings.Contains(strings.ToLower(string(encoded)), secretField) {
			t.Fatalf("projection exposes %s", secretField)
		}
	}
}

func TestValidation(t *testing.T) {
	for _, invalid := range []Identity{{}, func() Identity { i := identity("a"); i.Generation = 0; return i }(), func() Identity { i := identity("a"); i.TaskID = "has space"; return i }()} {
		if _, err := New(invalid, digest); !errors.Is(err, Invalid) {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"", strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		if _, err := New(identity("a"), d); !errors.Is(err, Invalid) {
			t.Fatal(err)
		}
	}
}

func TestComputerResultBindsExactCallAndLostAckNeverResumes(t *testing.T) {
	turn, b := running(t)
	turn, err := turn.RequestComputer(b, "call-a")
	if err != nil {
		t.Fatal(err)
	}
	if turn.Snapshot().OutstandingCallID != "call-a" {
		t.Fatal("Activity lost pending tool")
	}
	if _, err := turn.Delta(b, 1); !errors.Is(err, Transition) {
		t.Fatal("delta while waiting for tool", err)
	}
	if _, err := turn.ResolveComputer(b, "foreign-call"); !errors.Is(err, Correlation) {
		t.Fatal(err)
	}
	foreign := b
	foreign.Reservation.Identity.Generation++
	if _, err := turn.ResolveComputer(foreign, "call-a"); !errors.Is(err, Correlation) {
		t.Fatal(err)
	}
	resolved, err := turn.ResolveComputer(b, "call-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolved.Delta(b, 1); err != nil {
		t.Fatal(err)
	}
	unknown, err := turn.Finish(b, Result{ID: "unknown-tool", Outcome: UnknownOutcome, Code: "TOOL_RESULT_ACK_LOST"})
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Snapshot().OutstandingCallID != "" || unknown.phase != Unknown {
		t.Fatal("unknown kept a resumable call")
	}
	if _, err := unknown.ResolveComputer(b, "call-a"); !errors.Is(err, Correlation) {
		t.Fatal(err)
	}
	if _, err := unknown.RequestComputer(b, "call-a"); !errors.Is(err, Transition) {
		t.Fatal(err)
	}
	if _, err := unknown.Dispatch(b); !errors.Is(err, Transition) {
		t.Fatal(err)
	}
}

func TestQuiescenceMustFollowLatestOutputAndNameExactResult(t *testing.T) {
	turn, b := running(t)
	turn, err := turn.Delta(b, 9)
	if err != nil {
		t.Fatal(err)
	}
	turn, err = turn.Finish(b, Result{ID: "result-a", Outcome: Completed, Code: "COMPLETED"})
	if err != nil {
		t.Fatal(err)
	}
	for _, sequence := range []uint64{0, 8, 9} {
		changed, err := turn.Settle(QuiescenceEvidence{Binding: b, ResultID: "result-a", Sequence: sequence, Confirmed: true})
		if !errors.Is(err, Sequence) || changed != turn {
			t.Fatal("stale quiescence changed result lifecycle", err)
		}
	}
	changed, err := turn.Settle(QuiescenceEvidence{Binding: b, ResultID: "foreign-result", Sequence: 10, Confirmed: true})
	if !errors.Is(err, Correlation) || changed != turn {
		t.Fatal("foreign result settled lifecycle", err)
	}
	changed, err = turn.Settle(QuiescenceEvidence{Binding: b, ResultID: "result-a", Sequence: 10})
	if !errors.Is(err, Unsettled) || changed != turn {
		t.Fatal("unconfirmed observation settled lifecycle", err)
	}
	settled, err := turn.Settle(QuiescenceEvidence{Binding: b, ResultID: "result-a", Sequence: 10, Confirmed: true})
	if err != nil || !settled.settled || settled.Reusable() {
		t.Fatal("quiescence was not independent of delivery ACK", err)
	}
}

func TestComputerHistoryIsBoundedWithoutEvictingOldIDs(t *testing.T) {
	turn, b := running(t)
	for n := 0; n < MaxComputerCalls; n++ {
		callID := fmt.Sprintf("call-%d", n)
		requested, err := turn.RequestComputer(b, callID)
		if err != nil {
			t.Fatal(err)
		}
		if turn.callID != "" || turn.callCount != n || turn.usedCallIDs[n] != "" {
			t.Fatal("accepted request mutated its previous Turn value")
		}
		turn, err = requested.ResolveComputer(b, callID)
		if err != nil {
			t.Fatal(err)
		}
	}
	unchanged, err := turn.RequestComputer(b, "one-more-call")
	if !errors.Is(err, Capacity) || unchanged != turn {
		t.Fatal("deduplication capacity was exceeded", err)
	}
	unchanged, err = turn.RequestComputer(b, "call-0")
	if !errors.Is(err, Conflict) || unchanged != turn {
		t.Fatal("old call ID was evicted at capacity", err)
	}
	unchanged, err = turn.ResolveComputer(b, "call-0")
	if !errors.Is(err, Correlation) || unchanged != turn {
		t.Fatal("resolved call ACK became live again", err)
	}
}

func TestOneHomeAcceptanceAdoptsCIDWithoutChangingPhysicalIdentity(t *testing.T) {
	v, b := prepared(t)
	v.binding.Document.ProviderState = ProviderHome
	v.binding.Document.ConversationID = ""
	b = v.binding
	v, err := v.Dispatch(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Accept(b); err == nil {
		t.Fatal("unproven Home accepted")
	}
	bad := b
	bad.Document.DocumentGeneration++
	if next, err := v.AcceptConversation(bad, "real-cid"); err == nil || next != v {
		t.Fatal("stale scope adopted")
	}
	adopted, err := v.AcceptConversation(b, "real-cid")
	if err != nil {
		t.Fatal(err)
	}
	if adopted.binding.Reservation != b.Reservation || adopted.binding.Document.ViewID != b.Document.ViewID || adopted.binding.Document.DocumentGeneration != b.Document.DocumentGeneration || adopted.binding.Document.ConversationID != "real-cid" || !adopted.accepted {
		t.Fatal("incorrect adoption")
	}
	if next, err := adopted.AcceptConversation(adopted.binding, "different-cid"); err == nil || next != adopted {
		t.Fatal("second adoption changed history")
	}
	if _, err := adopted.Dispatch(adopted.binding); err == nil {
		t.Fatal("adoption reopened Send")
	}
	for _, d := range []Document{{ProviderState: ProviderHome, ViewID: "v", ViewGeneration: 1, DocumentGeneration: 1, ConversationID: "fake"}, {ProviderState: ProviderBound, ViewID: "v", ViewGeneration: 1, DocumentGeneration: 1}, {ProviderState: "fake", ViewID: "v", ViewGeneration: 1, DocumentGeneration: 1, ConversationID: "real"}} {
		if d.valid() {
			t.Fatal("invalid provider state accepted")
		}
	}
}

func TestLiveAgreesWithThePhaseAndItsResult(t *testing.T) {
	for _, c := range []struct {
		snapshot Snapshot
		live     bool
		err      error
	}{
		{Snapshot{Phase: Admitted}, true, nil},
		{Snapshot{Phase: Pending}, true, nil},
		{Snapshot{Phase: Running}, true, nil},
		{Snapshot{Phase: AwaitingOwner}, true, nil},
		{Snapshot{Phase: ResultReady, HasResult: true}, false, nil},
		{Snapshot{Phase: Delivered, HasResult: true}, false, nil},
		{Snapshot{Phase: Cancelled, HasResult: true}, false, nil},
		{Snapshot{Phase: Unknown}, false, Unsettled},
		{Snapshot{Phase: Running, HasResult: true, Result: Result{Outcome: UnknownOutcome}}, false, Unsettled},
		{Snapshot{Phase: Running, HasResult: true}, false, Invalid},
		{Snapshot{Phase: Delivered}, false, Invalid},
		{Snapshot{Phase: "provider-ready"}, false, Invalid},
	} {
		if live, err := c.snapshot.Live(); live != c.live || err != c.err {
			t.Fatal(c.snapshot.Phase, c.snapshot.HasResult, live, err)
		}
	}
}

func TestOnlyAnUntouchedAdmissionIsBare(t *testing.T) {
	if !(Snapshot{Phase: Admitted}).Bare() {
		t.Fatal("untouched admission")
	}
	for _, moved := range []Snapshot{{Phase: Pending}, {Phase: Admitted, Reserved: true}, {Phase: Admitted, Bound: true}, {Phase: Admitted, SendIntent: true}, {Phase: Admitted, HasResult: true}, {Phase: Admitted, OutstandingCallID: "call"}} {
		if moved.Bare() {
			t.Fatalf("bare after it moved: %+v", moved)
		}
	}
}

func TestOnlyACompletedDeliveredAndSettledTurnIsFollowable(t *testing.T) {
	done := Snapshot{HasResult: true, Result: Result{Outcome: Completed}, DeliveryAcknowledged: true, LifecycleSettled: true}
	if !done.Followable() {
		t.Fatal("completed turn")
	}
	for name, change := range map[string]func(*Snapshot){
		"no result":      func(s *Snapshot) { s.HasResult = false },
		"refused":        func(s *Snapshot) { s.Result.Outcome = Refused },
		"unknown":        func(s *Snapshot) { s.Result.Outcome = UnknownOutcome },
		"unacknowledged": func(s *Snapshot) { s.DeliveryAcknowledged = false },
		"unsettled":      func(s *Snapshot) { s.LifecycleSettled = false },
		"open call":      func(s *Snapshot) { s.OutstandingCallID = "call" },
	} {
		s := done
		change(&s)
		if s.Followable() {
			t.Error(name)
		}
	}
}
