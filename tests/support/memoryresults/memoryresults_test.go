package memoryresults

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
)

func scopeFixture() journal.Scope {
	return journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
}

func rootFixture() journal.Root { return journal.Root{Device: 1, Inode: 3, OwnerUID: 501} }

func bindingFixture() turn.TurnBinding {
	return turn.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 11, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 9007199254740993}
}

func requestFixture() store.RetainRequest {
	return store.RetainRequest{Binding: bindingFixture(), Result: turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, Payload: []byte("real retained bytes")}
}

func memoryFixture(t *testing.T, limits result.Limits) (*Store, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	m, err := New(ctx, rootFixture(), scopeFixture(), limits)
	if err != nil {
		t.Fatal(err)
	}
	return m, cancel
}

func TestReceiptAttestsRealIndependentBytesAndKnownDuplicateAtCapacity(t *testing.T) {
	m, _ := memoryFixture(t, result.Limits{Results: 1, ResultBytes: 64, TotalBytes: 64})
	request := requestFixture()
	receipt, err := m.Retain(context.Background(), request)
	if err != nil || receipt.Binding != request.Binding || receipt.Result != request.Result || receipt.Bytes != len(request.Payload) {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
	original := append([]byte(nil), request.Payload...)
	request.Payload[0] = 'X'
	receipt.Bytes = 0
	receipt.Binding.TurnGeneration++
	stored := m.entries[request.Binding.OperationID]
	if !bytes.Equal(stored.payload, original) || stored.receipt.Bytes != len(original) || stored.receipt.Binding != request.Binding {
		t.Fatal("caller bytes/receipt aliased retained storage")
	}
	request.Payload = original
	duplicate, err := m.Retain(context.Background(), request)
	if err != nil || *duplicate != stored.receipt || len(m.entries) != 1 || m.usedBytes != len(original) {
		t.Fatal("known duplicate consumed capacity or changed receipt", err)
	}
	next := request
	next.Binding.OperationID = "next-operation"
	if receipt, err := m.Retain(context.Background(), next); receipt != nil || !errors.Is(err, result.Capacity) {
		t.Fatal("capacity evicted retained result", err)
	}
	if !bytes.Equal(m.entries[request.Binding.OperationID].payload, original) {
		t.Fatal("capacity changed old bytes")
	}
}

func TestConflictingFullBindingMetadataAndBytesNeverOverwrite(t *testing.T) {
	cases := map[string]func(*store.RetainRequest){
		"owner":       func(r *store.RetainRequest) { r.Binding.OwnerID = "other" },
		"session":     func(r *store.RetainRequest) { r.Binding.SessionID = "other" },
		"task":        func(r *store.RetainRequest) { r.Binding.TaskID = "other" },
		"epoch":       func(r *store.RetainRequest) { r.Binding.TaskEpoch++ },
		"participant": func(r *store.RetainRequest) { r.Binding.ParticipantID = "other" },
		"turn":        func(r *store.RetainRequest) { r.Binding.TurnID = "other" },
		"generation":  func(r *store.RetainRequest) { r.Binding.TurnGeneration++ },
		"result-id":   func(r *store.RetainRequest) { r.Result.ID = "other" },
		"outcome":     func(r *store.RetainRequest) { r.Result.Outcome = turn.UnknownOutcome },
		"code":        func(r *store.RetainRequest) { r.Result.Code = "UNKNOWN" },
		"bytes":       func(r *store.RetainRequest) { r.Payload = []byte("REAL retained bytes") },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			m, _ := memoryFixture(t, result.TextLimits())
			original := requestFixture()
			if _, err := m.Retain(context.Background(), original); err != nil {
				t.Fatal(err)
			}
			changed := requestFixture()
			change(&changed)
			if receipt, err := m.Retain(context.Background(), changed); receipt != nil || !errors.Is(err, result.Conflict) {
				t.Fatal("changed operation returned proof", err)
			}
			stored := m.entries[original.Binding.OperationID]
			if !bytes.Equal(stored.payload, original.Payload) || stored.receipt.Binding != original.Binding || stored.receipt.Result != original.Result || len(m.entries) != 1 {
				t.Fatal("conflict overwrote original")
			}
		})
	}
}

func TestInvalidRequestsAndScopeRefuseWithoutStorage(t *testing.T) {
	cases := map[string]struct {
		change func(*store.RetainRequest)
		want   error
	}{
		"profile":       {func(r *store.RetainRequest) { r.Binding.ProfileID = "other" }, result.Mismatch},
		"backend":       {func(r *store.RetainRequest) { r.Binding.BackendGeneration = "other" }, result.Mismatch},
		"empty-owner":   {func(r *store.RetainRequest) { r.Binding.OwnerID = "" }, result.Invalid},
		"space-id":      {func(r *store.RetainRequest) { r.Binding.ParticipantID = "raw prompt" }, result.Invalid},
		"long-id":       {func(r *store.RetainRequest) { r.Binding.TurnID = strings.Repeat("x", 121) }, result.Invalid},
		"bad-utf8-id":   {func(r *store.RetainRequest) { r.Binding.OperationID = string([]byte{255}) }, result.Invalid},
		"epoch":         {func(r *store.RetainRequest) { r.Binding.TaskEpoch = 0 }, result.Invalid},
		"generation":    {func(r *store.RetainRequest) { r.Binding.TurnGeneration = 0 }, result.Invalid},
		"result-id":     {func(r *store.RetainRequest) { r.Result.ID = "" }, result.Invalid},
		"outcome":       {func(r *store.RetainRequest) { r.Result.Outcome = "raw" }, result.Invalid},
		"empty-code":    {func(r *store.RetainRequest) { r.Result.Code = "" }, result.Invalid},
		"raw-code":      {func(r *store.RetainRequest) { r.Result.Code = "private error message" }, result.Invalid},
		"prefix-code":   {func(r *store.RetainRequest) { r.Result.Code = "_UNKNOWN" }, result.Invalid},
		"large-payload": {func(r *store.RetainRequest) { r.Payload = make([]byte, result.MaxResultBytes+1) }, result.Invalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m, _ := memoryFixture(t, result.TextLimits())
			request := requestFixture()
			c.change(&request)
			if receipt, err := m.Retain(context.Background(), request); receipt != nil || !errors.Is(err, c.want) {
				t.Fatalf("receipt=%+v err=%v", receipt, err)
			}
			if len(m.entries) != 0 || m.usedBytes != 0 {
				t.Fatal("invalid request stored")
			}
		})
	}
}

func TestPayloadAndEntryBudgetsIncludeZeroByteOutcomesWithoutEviction(t *testing.T) {
	t.Run("total-bytes", func(t *testing.T) {
		m, _ := memoryFixture(t, result.Limits{Results: 3, ResultBytes: 4, TotalBytes: 5})
		r := requestFixture()
		r.Payload = []byte{0, 255, 1, 2}
		if _, err := m.Retain(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		next := r
		next.Binding.OperationID = "next"
		next.Payload = []byte{3, 4}
		if receipt, err := m.Retain(context.Background(), next); receipt != nil || !errors.Is(err, result.Capacity) {
			t.Fatal("byte bound exceeded", err)
		}
		if m.usedBytes != 4 || !bytes.Equal(m.entries[r.Binding.OperationID].payload, r.Payload) {
			t.Fatal("failed retention changed bytes")
		}
	})
	t.Run("empty-outcomes", func(t *testing.T) {
		m, _ := memoryFixture(t, result.Limits{Results: 1, ResultBytes: 1, TotalBytes: 1})
		r := requestFixture()
		r.Payload = nil
		r.Result.Outcome = turn.Refused
		r.Result.Code = "REFUSED"
		receipt, err := m.Retain(context.Background(), r)
		if err != nil || receipt.Bytes != 0 || len(m.entries) != 1 {
			t.Fatal("zero-byte result absent", err)
		}
		next := r
		next.Binding.OperationID = "next"
		if receipt, err := m.Retain(context.Background(), next); receipt != nil || !errors.Is(err, result.Capacity) {
			t.Fatal("zero bytes bypassed entry bound", err)
		}
	})
}

func TestConcurrentRetentionIsBoundedAndAtomic(t *testing.T) {
	m, _ := memoryFixture(t, result.Limits{Results: 8, ResultBytes: 1, TotalBytes: 8})
	start := make(chan struct{})
	errs := make(chan error, 32)
	var wg sync.WaitGroup
	for n := 0; n < 32; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start
			r := requestFixture()
			r.Binding.OperationID = fmt.Sprintf("operation-%d", n)
			r.Binding.TurnID = fmt.Sprintf("turn-%d", n)
			r.Payload = []byte{byte(n)}
			receipt, err := m.Retain(context.Background(), r)
			if err == nil && (receipt == nil || receipt.Binding != r.Binding || receipt.Bytes != 1) {
				err = errors.New("incorrect concurrent receipt")
			}
			errs <- err
		}(n)
	}
	close(start)
	wg.Wait()
	close(errs)
	successes, capacity := 0, 0
	for err := range errs {
		if err == nil {
			successes++
		} else if errors.Is(err, result.Capacity) {
			capacity++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 8 || capacity != 24 || len(m.entries) != 8 || m.usedBytes != 8 {
		t.Fatal("concurrent bound/atomicity failed", successes, capacity)
	}
}

func TestLifetimeAndRequestCancellationNeverMintRetentionOrACK(t *testing.T) {
	m, cancelLifetime := memoryFixture(t, result.TextLimits())
	r := requestFixture()
	if _, err := m.Retain(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); !errors.Is(err, Active) || len(m.entries) != 1 {
		t.Fatal("active close discarded unacknowledged bytes", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if receipt, err := m.Retain(ctx, r); receipt != nil || !errors.Is(err, result.Unavailable) {
		t.Fatal("cancelled request returned proof", err)
	}
	if receipt, err := m.Retain(nil, r); receipt != nil || !errors.Is(err, result.Invalid) {
		t.Fatal("nil context accepted", err)
	}
	cancelLifetime()
	if receipt, err := m.Retain(context.Background(), r); receipt != nil || !errors.Is(err, result.Unavailable) {
		t.Fatal("ended lifetime returned proof", err)
	}
	if len(m.entries) != 1 {
		t.Fatal("cancellation silently evicted result")
	}
	if err := m.Close(); err != nil || len(m.entries) != 0 || m.usedBytes != 0 {
		t.Fatal("ended store not closed", err)
	}
	if err := m.Close(); err != nil {
		t.Fatal("close not idempotent", err)
	}
	if receipt, err := m.Retain(context.Background(), r); receipt != nil || !errors.Is(err, result.Unavailable) {
		t.Fatal("closed store admitted result", err)
	}
	fresh, err := New(context.Background(), rootFixture(), journal.Scope{ProfileID: "profile", BackendGeneration: "fresh-backend"}, result.TextLimits())
	if err != nil || len(fresh.entries) != 0 {
		t.Fatal("fresh memory restored old bytes", err)
	}
	if receipt, err := fresh.Retain(context.Background(), r); receipt != nil || !errors.Is(err, result.Mismatch) {
		t.Fatal("old binding entered fresh backend", err)
	}
}

func TestMemoryReadsItsExactPublicationUntilItIsFenced(t *testing.T) {
	m, _ := memoryFixture(t, result.TextLimits())
	ctx, request := context.Background(), requestFixture()
	receipt, err := m.Retain(ctx, request)
	if err != nil || !receipt.Publication.Valid() || receipt.Publication.Root != rootFixture() {
		t.Fatal("receipt without a publication", receipt, err)
	}
	exact := store.ResultRead{Binding: request.Binding, Result: request.Result, Publication: receipt.Publication}
	read, err := m.Read(ctx, exact)
	if err != nil || read.Binding != request.Binding || read.Result != request.Result || !bytes.Equal(read.Payload, request.Payload) {
		t.Fatal("retained result differs", read, err)
	}
	read.Payload[0] = 'X'
	if again, err := m.Read(ctx, exact); err != nil || !bytes.Equal(again.Payload, request.Payload) {
		t.Fatal("read aliased retained storage", err)
	}
	crossed := exact
	crossed.Publication.Digest[0]++
	if got, err := m.Read(ctx, crossed); got != nil || !errors.Is(err, result.Mismatch) {
		t.Fatal("crossed publication read", err)
	}
	if err := m.Fence(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Read(ctx, exact); got != nil || !errors.Is(err, result.Unknown) {
		t.Fatal("fenced store read", err)
	}
	if got, err := m.Retain(ctx, request); got != nil || !errors.Is(err, result.Unknown) {
		t.Fatal("fenced store retained", err)
	}
}

type nilContextFixture struct{ context.Context }

func TestConstructorAndZeroValueRefuseInvalidComposition(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	var typedNil *nilContextFixture
	cases := []struct {
		ctx    context.Context
		root   journal.Root
		scope  journal.Scope
		limits result.Limits
	}{
		{nil, rootFixture(), scopeFixture(), result.TextLimits()}, {typedNil, rootFixture(), scopeFixture(), result.TextLimits()}, {cancelled, rootFixture(), scopeFixture(), result.TextLimits()},
		{context.Background(), rootFixture(), journal.Scope{}, result.TextLimits()}, {context.Background(), rootFixture(), scopeFixture(), result.Limits{}},
		{context.Background(), rootFixture(), scopeFixture(), result.Limits{Results: result.MaxResults + 1, ResultBytes: result.MaxResultBytes, TotalBytes: result.MaxTotalBytes}},
		{context.Background(), rootFixture(), scopeFixture(), result.Limits{Results: 1, ResultBytes: result.MaxResultBytes + 1, TotalBytes: result.MaxTotalBytes}},
		{context.Background(), rootFixture(), scopeFixture(), result.Limits{Results: 1, ResultBytes: 4, TotalBytes: 3}}, {context.Background(), rootFixture(), scopeFixture(), result.Limits{Results: 1, ResultBytes: 4, TotalBytes: result.MaxTotalBytes + 1}},
		{context.Background(), journal.Root{}, scopeFixture(), result.TextLimits()},
	}
	for n, c := range cases {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			if m, err := New(c.ctx, c.root, c.scope, c.limits); m != nil || !errors.Is(err, result.Invalid) {
				t.Fatal("invalid constructor", err)
			}
		})
	}
	var m *Store
	if receipt, err := m.Retain(context.Background(), requestFixture()); receipt != nil || !errors.Is(err, result.Invalid) {
		t.Fatal("nil store accepted", err)
	}
	if receipt, err := new(Store).Retain(context.Background(), requestFixture()); receipt != nil || !errors.Is(err, result.Unavailable) {
		t.Fatal("zero store accepted", err)
	}
}

// These journeys use the actual lifecycle owner, actual browser adapter and
// production byte retention. Exchange/journal are CPU doubles, not native/live
// provider, durable-filesystem or process-restart evidence.
type clockFixture struct{}

func (clockFixture) NowMillis() uint64 { return 10 }

type exchangeFixture struct{ calls []bridge.Command }

func (e *exchangeFixture) Exchange(_ context.Context, c bridge.Command) (bridge.Reply, error) {
	e.calls = append(e.calls, c)
	switch r := c.(type) {
	case bridge.PrepareCommand:
		cid := "saved-conversation"
		if r.Target.Mode == "owned-saved" {
			cid = r.Target.ConversationID
		}
		state, saved := "home", false
		if r.Target.Mode == "new-saved" {
			cid = ""
		} else {
			state, saved = "bound", true
		}
		return bridge.PreparedReply{Saved: saved, Readiness: "ready", Binding: bridge.Binding{ProviderState: state, Lease: r.Lease, ViewID: "view", ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationID: cid}}, nil
	case bridge.VerifySendCommand:
		return bridge.VerifiedReply{Verification: bridge.Verification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: fixtureFacts(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, EvidenceID: "proof-" + r.Binding.Lease.Identity.OperationID}}, nil
	case bridge.SendCommand:
		return bridge.SentReply{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: "submitted"}, nil
	case bridge.ObserveCommand:
		suffix := r.Binding.Lease.Identity.TurnID
		event := bridge.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, ObservedAtMillis: 2, UserTurnID: "user-" + suffix, ReplyID: "reply-" + suffix}
		switch r.AfterSequence {
		case 0:
			event.Kind = "accepted"
			if r.Binding.ProviderState == "home" {
				event.ProviderConversationID = "saved-conversation"
			}
		case 1:
			event.Kind = "answer-delta"
			event.SegmentID = "segment-" + suffix
			event.Text = "stored lifecycle answer:" + suffix
		case 2:
			event.Kind = "completed"
		case 3:
			event.Kind = "quiescent"
		default:
			return bridge.ObservedReply{}, nil
		}
		return bridge.ObservedReply{Events: []bridge.Observation{event}}, nil
	}
	return nil, errors.New("unexpected CPU command")
}

type journalFixture struct {
	revision uint64
	writes   []repo.JournalWrite
}

func (*journalFixture) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s, Root: rootFixture()}, nil
}

func (j *journalFixture) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	if w.PreviousRevision != j.revision {
		return nil, errors.New("fixture revision")
	}
	j.revision = w.Revision
	j.writes = append(j.writes, w)
	return &repo.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*journalFixture) Retire(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

const deadline = 1000000

func serviceFixture(t *testing.T, limits result.Limits) (*lifecycle.Capability, *Store, *exchangeFixture, *journalFixture, conversation.Input) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	memory, err := New(ctx, rootFixture(), scopeFixture(), limits)
	if err != nil {
		t.Fatal(err)
	}
	exchange, journal := &exchangeFixture{}, &journalFixture{}
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: "profile", BackendGeneration: "backend"}, exchange, clockFixture{})
	if err != nil {
		t.Fatal(err)
	}
	routes := &pages{Browser: adapter}
	service, err := lifecycle.New(ctx, scopeFixture(), lifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: routes, Results: memory, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[service] = routes
	input := conversation.Input{Required: selection.RequiredControls{Model: true, Effort: true, Mode: true}, Binding: bindingFixture(), Selection: selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low", Mode: "standard"}, Prompt: "private fixture prompt"}
	return service, memory, exchange, journal, input
}

func finishFixture(t *testing.T, c capability.LiveConversation) {
	t.Helper()
	if err := c.Send(context.Background(), deadline); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		if err := c.Observe(context.Background(), deadline); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRealLifecycleDeliveryACKAndFollowupKeepStoredBytesOutsideActivity(t *testing.T) {
	if result.TextLimits().ResultBytes != lifecycle.OutputBytesLimit {
		t.Fatal("retention text bound differs from owner")
	}
	service, memory, exchange, journal, input := serviceFixture(t, result.TextLimits())
	ctx := context.Background()
	first, err := createOn(service, ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	firstBinding, err := prepareOn(service, ctx, deadline)
	if err != nil {
		t.Fatal(err)
	}
	finishFixture(t, first)
	delivered, err := first.Result(ctx)
	if err != nil || !delivered.Complete || delivered.Acknowledged || delivered.Text != "stored lifecycle answer:turn" {
		t.Fatal("first retained result unavailable", err)
	}
	stored := memory.entries[input.Binding.OperationID]
	if string(stored.payload) != delivered.Text || stored.receipt.Binding != input.Binding || stored.receipt.Result.ID != delivered.ResultID || stored.receipt.Bytes != len(delivered.Text) {
		t.Fatal("real bytes missing behind delivery receipt")
	}
	if err := acknowledgeOn(ctx, first, "wrong-result"); err == nil {
		t.Fatal("wrong client ACK accepted")
	}
	afterWrongACK, err := first.Result(ctx)
	if err != nil || afterWrongACK.Acknowledged {
		t.Fatal("wrong ACK changed state", err)
	}
	nextInput := input
	nextInput.Binding.OperationID = "next-operation"
	nextInput.Binding.TurnID = "next-turn"
	nextInput.Binding.TurnGeneration++
	if _, err := followOn(service, ctx, first, nextInput); err == nil {
		t.Fatal("slot reused before ACK/settlement")
	}
	if err := acknowledgeOn(ctx, first, delivered.ResultID); err != nil {
		t.Fatal(err)
	}
	if len(memory.entries) != 1 || string(memory.entries[input.Binding.OperationID].payload) != delivered.Text {
		t.Fatal("ACK evicted delivery bytes")
	}
	if _, err := followOn(service, ctx, first, nextInput); err == nil {
		t.Fatal("ACK fabricated quiescence")
	}
	if err := first.Observe(ctx, deadline); err != nil {
		t.Fatal(err)
	}
	next, err := followOn(service, ctx, first, nextInput)
	if err != nil {
		t.Fatal(err)
	}
	nextBinding, err := prepareOn(service, ctx, deadline)
	if err != nil || nextBinding.ConversationID != "saved-conversation" || firstBinding.ConversationID != "" || nextBinding.Lease.SlotGeneration != firstBinding.Lease.SlotGeneration+1 {
		t.Fatal("follow-up binding/reuse differs", err)
	}
	finishFixture(t, next)
	nextResult, err := next.Result(ctx)
	if err != nil || !nextResult.Complete || nextResult.Text != "stored lifecycle answer:next-turn" || len(memory.entries) != 2 {
		t.Fatal("follow-up delivery missing", err)
	}
	if string(memory.entries[input.Binding.OperationID].payload) != delivered.Text || string(memory.entries[nextInput.Binding.OperationID].payload) != nextResult.Text {
		t.Fatal("slot reuse changed historical bytes")
	}
	before := len(exchange.calls)
	replay, err := createOn(service, ctx, input)
	if err != nil || replay != first {
		t.Fatal("known same-ID replay not original owner", err)
	}
	read, err := replay.Result(ctx)
	if err != nil || !read.Acknowledged || read.Text != delivered.Text || len(exchange.calls) != before {
		t.Fatal("reconnect/read repeated browser operation", err)
	}
	activity, err := json.Marshal(journal.writes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(activity), input.Prompt) || strings.Contains(string(activity), "stored lifecycle answer") {
		t.Fatal("private bytes persisted in journal/Activity")
	}
	sends := 0
	for _, command := range exchange.calls {
		if send, ok := command.(bridge.SendCommand); ok {
			sends++
			if sends == 2 && (send.Verification.PreviousUserTurnID != "user-turn" || send.Verification.PreviousReplyID != "reply-turn") {
				t.Fatal("logical lineage lost")
			}
		}
	}
	if sends != 2 {
		t.Fatal("extra physical Send intent", sends)
	}
}

func TestRetentionCapacityDoesNotPublishFalseCompletedResultOrResend(t *testing.T) {
	service, memory, exchange, _, input := serviceFixture(t, result.Limits{Results: 1, ResultBytes: result.MaxResultBytes, TotalBytes: result.MaxResultBytes})
	old := requestFixture()
	old.Binding.OperationID = "occupied-operation"
	old.Binding.TurnID = "occupied-turn"
	if _, err := memory.Retain(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c, err := createOn(service, ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareOn(service, ctx, deadline); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, deadline); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := c.Observe(ctx, deadline); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Observe(ctx, deadline); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal("storage failure became known result", err)
	}
	if got, err := c.Result(ctx); got != nil || !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal("false completed delivery", err)
	}
	before := len(exchange.calls)
	if err := c.Send(ctx, deadline); err == nil {
		t.Fatal("Send repeated after retention failure")
	}
	if len(exchange.calls) != before || len(memory.entries) != 1 || string(memory.entries[old.Binding.OperationID].payload) != string(old.Payload) {
		t.Fatal("failed result retried or evicted old bytes")
	}
}

func fixtureFacts(s bridge.Selection) bridge.SelectionFacts {
	known := func(v string) bridge.ControlFact {
		if v == "" {
			return bridge.ControlFact{}
		}
		return bridge.ControlFact{Value: v, Literal: "visible-" + v, Source: "public-control"}
	}
	return bridge.SelectionFacts{Model: known(s.ModelID), Effort: known(s.Effort), Mode: known(s.Mode), Connector: known(s.ConnectorID), ObservedAtMillis: 9}
}

func TestMemoryRetainsAndComparesCompleteConversationMetadata(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := requestFixture()
	s := selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low"}
	f := (selection.Facts{Model: selection.ControlFact{Value: "model", Literal: "Model", Source: selection.FactPublicControl}, ObservedAtMillis: 1}).Projection()
	r.Conversation = conversation.Retained{ProviderConversationID: "conversation", ProviderUserTurnID: "user", ProviderReplyID: "reply", Requested: s, Observed: f, Complete: true,
		Evidence: selection.Evidence{Requested: s, Admitted: s, Observed: f, ResolutionSource: "unknown", AdmissionSource: "chat-policy", ObservationSource: "field-facts", PinnedSource: "configured-pinned-scope", EvidenceID: "evidence"}}
	m, err := New(ctx, rootFixture(), journal.Scope{ProfileID: r.Binding.ProfileID, BackendGeneration: r.Binding.BackendGeneration}, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.Retain(ctx, r)
	if err != nil || first.Conversation != r.Conversation {
		t.Fatal("metadata not retained", err)
	}
	first.Conversation.ProviderReplyID = "mutated-return"
	again, err := m.Retain(ctx, r)
	if err != nil || again.Conversation != r.Conversation {
		t.Fatal("returned receipt aliases store", err)
	}
	for _, mutate := range []func(*store.RetainRequest){
		func(x *store.RetainRequest) { x.Conversation.ProviderReplyID = "changed-reply" },
		func(x *store.RetainRequest) { x.Conversation.Evidence.EvidenceID = "changed-evidence" },
		func(x *store.RetainRequest) { x.Conversation = conversation.Retained{} },
	} {
		changed := r
		mutate(&changed)
		if _, err := m.Retain(ctx, changed); !errors.Is(err, result.Conflict) {
			t.Fatal("changed metadata reused exact receipt", err)
		}
	}
	changed := r
	changed.Binding.OperationID = "new-result"
	changed.Conversation.Complete = false
	if _, err := m.Retain(ctx, changed); !errors.Is(err, result.Invalid) {
		t.Fatal("invalid metadata retained", err)
	}
	if len(m.entries) != 1 {
		t.Fatal("refusal changed store")
	}
}

// pages keeps the route that each owner's browser was last asked to prepare.
type pages struct {
	client.Browser
	last domainbrowser.Binding
}

func (p *pages) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	reply, err := p.Browser.Prepare(r)
	if reply != nil {
		p.last = reply.Binding
	}
	return reply, err
}

var pagesOf = map[*lifecycle.Capability]*pages{}

func prepareOn(s *lifecycle.Capability, ctx context.Context, deadline uint64) (*domainbrowser.Binding, error) {
	if _, err := s.PrepareNext(ctx, deadline); err != nil {
		return nil, err
	}
	page := pagesOf[s].last
	return &page, nil
}

func createOn(s *lifecycle.Capability, ctx context.Context, input conversation.Input) (capability.LiveConversation, error) {
	return s.Create(ctx, input)
}

func followOn(s *lifecycle.Capability, ctx context.Context, previous capability.LiveConversation, input conversation.Input) (capability.LiveConversation, error) {
	return s.Follow(ctx, previous, input)
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capability.LiveConversation, resultID string) error {
	binding, _ := c.Admission()
	return c.AcknowledgeResult(ctx, binding, resultID)
}
