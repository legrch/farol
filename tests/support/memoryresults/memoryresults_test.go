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

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	browserclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
)

func scopeFixture() journal.Scope {
	return journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
}

func rootFixture() journal.Root {
	return journal.Root{
		Device:   1,
		Inode:    3,
		OwnerUID: 501,
	}
}

func bindingFixture() turn.TurnBinding {
	return turn.TurnBinding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         11,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    9007199254740993,
	}
}

func requestFixture() repoport.RetainResultParams {
	return repoport.RetainResultParams{
		Binding: bindingFixture(),
		Result: turn.Result{
			ID:      "result",
			Outcome: turn.Completed,
			Code:    "COMPLETED",
		},
		Payload: []byte("real retained bytes"),
	}
}

func memoryFixture(t *testing.T, limits resultrepo.Limits) (*Store, context.CancelFunc) {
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
	m, _ := memoryFixture(t, resultrepo.Limits{
		Results:     1,
		ResultBytes: 64,
		TotalBytes:  64,
	})
	request := requestFixture()
	receipt, err := m.RetainResult(context.Background(), request)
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
	duplicate, err := m.RetainResult(context.Background(), request)
	if err != nil || *duplicate != stored.receipt || len(m.entries) != 1 || m.usedBytes != len(original) {
		t.Fatal("known duplicate consumed capacity or changed receipt", err)
	}
	next := request
	next.Binding.OperationID = "next-operation"
	if receipt, err := m.RetainResult(context.Background(), next); receipt != nil || !errors.Is(err, resultrepo.Capacity) {
		t.Fatal("capacity evicted retained result", err)
	}
	if !bytes.Equal(m.entries[request.Binding.OperationID].payload, original) {
		t.Fatal("capacity changed old bytes")
	}
}

func TestConflictingFullBindingMetadataAndBytesNeverOverwrite(t *testing.T) {
	cases := map[string]func(*repoport.RetainResultParams){
		"owner":       func(r *repoport.RetainResultParams) { r.Binding.OwnerID = "other" },
		"session":     func(r *repoport.RetainResultParams) { r.Binding.SessionID = "other" },
		"task":        func(r *repoport.RetainResultParams) { r.Binding.TaskID = "other" },
		"epoch":       func(r *repoport.RetainResultParams) { r.Binding.TaskEpoch++ },
		"participant": func(r *repoport.RetainResultParams) { r.Binding.ParticipantID = "other" },
		"turn":        func(r *repoport.RetainResultParams) { r.Binding.TurnID = "other" },
		"generation":  func(r *repoport.RetainResultParams) { r.Binding.TurnGeneration++ },
		"result-id":   func(r *repoport.RetainResultParams) { r.Result.ID = "other" },
		"outcome":     func(r *repoport.RetainResultParams) { r.Result.Outcome = turn.UnknownOutcome },
		"code":        func(r *repoport.RetainResultParams) { r.Result.Code = "UNKNOWN" },
		"bytes":       func(r *repoport.RetainResultParams) { r.Payload = []byte("REAL retained bytes") },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			m, _ := memoryFixture(t, resultrepo.TextLimits())
			original := requestFixture()
			if _, err := m.RetainResult(context.Background(), original); err != nil {
				t.Fatal(err)
			}
			changed := requestFixture()
			change(&changed)
			if receipt, err := m.RetainResult(context.Background(), changed); receipt != nil || !errors.Is(err, resultrepo.Conflict) {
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
		change func(*repoport.RetainResultParams)
		want   error
	}{
		"profile":       {func(r *repoport.RetainResultParams) { r.Binding.ProfileID = "other" }, resultrepo.Mismatch},
		"backend":       {func(r *repoport.RetainResultParams) { r.Binding.BackendGeneration = "other" }, resultrepo.Mismatch},
		"empty-owner":   {func(r *repoport.RetainResultParams) { r.Binding.OwnerID = "" }, resultrepo.Invalid},
		"space-id":      {func(r *repoport.RetainResultParams) { r.Binding.ParticipantID = "raw prompt" }, resultrepo.Invalid},
		"long-id":       {func(r *repoport.RetainResultParams) { r.Binding.TurnID = strings.Repeat("x", 121) }, resultrepo.Invalid},
		"bad-utf8-id":   {func(r *repoport.RetainResultParams) { r.Binding.OperationID = string([]byte{255}) }, resultrepo.Invalid},
		"epoch":         {func(r *repoport.RetainResultParams) { r.Binding.TaskEpoch = 0 }, resultrepo.Invalid},
		"generation":    {func(r *repoport.RetainResultParams) { r.Binding.TurnGeneration = 0 }, resultrepo.Invalid},
		"result-id":     {func(r *repoport.RetainResultParams) { r.Result.ID = "" }, resultrepo.Invalid},
		"outcome":       {func(r *repoport.RetainResultParams) { r.Result.Outcome = "raw" }, resultrepo.Invalid},
		"empty-code":    {func(r *repoport.RetainResultParams) { r.Result.Code = "" }, resultrepo.Invalid},
		"raw-code":      {func(r *repoport.RetainResultParams) { r.Result.Code = "private error message" }, resultrepo.Invalid},
		"prefix-code":   {func(r *repoport.RetainResultParams) { r.Result.Code = "_UNKNOWN" }, resultrepo.Invalid},
		"large-payload": {func(r *repoport.RetainResultParams) { r.Payload = make([]byte, resultrepo.MaxResultBytes+1) }, resultrepo.Invalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m, _ := memoryFixture(t, resultrepo.TextLimits())
			request := requestFixture()
			c.change(&request)
			if receipt, err := m.RetainResult(context.Background(), request); receipt != nil || !errors.Is(err, c.want) {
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
		m, _ := memoryFixture(t, resultrepo.Limits{
			Results:     3,
			ResultBytes: 4,
			TotalBytes:  5,
		})
		r := requestFixture()
		r.Payload = []byte{0, 255, 1, 2}
		if _, err := m.RetainResult(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		next := r
		next.Binding.OperationID = "next"
		next.Payload = []byte{3, 4}
		if receipt, err := m.RetainResult(context.Background(), next); receipt != nil || !errors.Is(err, resultrepo.Capacity) {
			t.Fatal("byte bound exceeded", err)
		}
		if m.usedBytes != 4 || !bytes.Equal(m.entries[r.Binding.OperationID].payload, r.Payload) {
			t.Fatal("failed retention changed bytes")
		}
	})
	t.Run("empty-outcomes", func(t *testing.T) {
		m, _ := memoryFixture(t, resultrepo.Limits{
			Results:     1,
			ResultBytes: 1,
			TotalBytes:  1,
		})
		r := requestFixture()
		r.Payload = nil
		r.Result.Outcome = turn.Refused
		r.Result.Code = "REFUSED"
		receipt, err := m.RetainResult(context.Background(), r)
		if err != nil || receipt.Bytes != 0 || len(m.entries) != 1 {
			t.Fatal("zero-byte result absent", err)
		}
		next := r
		next.Binding.OperationID = "next"
		if receipt, err := m.RetainResult(context.Background(), next); receipt != nil || !errors.Is(err, resultrepo.Capacity) {
			t.Fatal("zero bytes bypassed entry bound", err)
		}
	})
}

func TestConcurrentRetentionIsBoundedAndAtomic(t *testing.T) {
	m, _ := memoryFixture(t, resultrepo.Limits{
		Results:     8,
		ResultBytes: 1,
		TotalBytes:  8,
	})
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
			receipt, err := m.RetainResult(context.Background(), r)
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
		} else if errors.Is(err, resultrepo.Capacity) {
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
	m, cancelLifetime := memoryFixture(t, resultrepo.TextLimits())
	r := requestFixture()
	if _, err := m.RetainResult(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); !errors.Is(err, Active) || len(m.entries) != 1 {
		t.Fatal("active close discarded unacknowledged bytes", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if receipt, err := m.RetainResult(ctx, r); receipt != nil || !errors.Is(err, resultrepo.Unavailable) {
		t.Fatal("cancelled request returned proof", err)
	}
	if receipt, err := m.RetainResult(nil, r); receipt != nil || !errors.Is(err, resultrepo.Invalid) {
		t.Fatal("nil context accepted", err)
	}
	cancelLifetime()
	if receipt, err := m.RetainResult(context.Background(), r); receipt != nil || !errors.Is(err, resultrepo.Unavailable) {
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
	if receipt, err := m.RetainResult(context.Background(), r); receipt != nil || !errors.Is(err, resultrepo.Unavailable) {
		t.Fatal("closed store admitted result", err)
	}
	fresh, err := New(context.Background(), rootFixture(), journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "fresh-backend",
	}, resultrepo.TextLimits())
	if err != nil || len(fresh.entries) != 0 {
		t.Fatal("fresh memory restored old bytes", err)
	}
	if receipt, err := fresh.RetainResult(context.Background(), r); receipt != nil || !errors.Is(err, resultrepo.Mismatch) {
		t.Fatal("old binding entered fresh backend", err)
	}
}

func TestMemoryReadsItsExactPublicationUntilItIsFenced(t *testing.T) {
	m, _ := memoryFixture(t, resultrepo.TextLimits())
	ctx, request := context.Background(), requestFixture()
	receipt, err := m.RetainResult(ctx, request)
	if err != nil || !receipt.Publication.Valid() || receipt.Publication.Root != rootFixture() {
		t.Fatal("receipt without a publication", receipt, err)
	}
	exact := repoport.ReadResultParams{
		Binding:     request.Binding,
		Result:      request.Result,
		Publication: receipt.Publication,
	}
	read, err := m.ReadResult(ctx, exact)
	if err != nil || read.Binding != request.Binding || read.Result != request.Result || !bytes.Equal(read.Payload, request.Payload) {
		t.Fatal("retained result differs", read, err)
	}
	read.Payload[0] = 'X'
	if again, err := m.ReadResult(ctx, exact); err != nil || !bytes.Equal(again.Payload, request.Payload) {
		t.Fatal("read aliased retained storage", err)
	}
	crossed := exact
	crossed.Publication.Digest[0]++
	if got, err := m.ReadResult(ctx, crossed); got != nil || !errors.Is(err, resultrepo.Mismatch) {
		t.Fatal("crossed publication read", err)
	}
	if err := m.FenceResults(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := m.ReadResult(ctx, exact); got != nil || !errors.Is(err, resultrepo.Unknown) {
		t.Fatal("fenced store read", err)
	}
	if got, err := m.RetainResult(ctx, request); got != nil || !errors.Is(err, resultrepo.Unknown) {
		t.Fatal("fenced store retained", err)
	}
}

type nilContextFixture struct {
	context.Context
}

func TestConstructorAndZeroValueRefuseInvalidComposition(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	var typedNil *nilContextFixture
	cases := []struct {
		ctx    context.Context
		root   journal.Root
		scope  journal.Scope
		limits resultrepo.Limits
	}{
		{nil, rootFixture(), scopeFixture(), resultrepo.TextLimits()}, {typedNil, rootFixture(), scopeFixture(), resultrepo.TextLimits()}, {cancelled, rootFixture(), scopeFixture(), resultrepo.TextLimits()},
		{context.Background(), rootFixture(), journal.Scope{}, resultrepo.TextLimits()}, {context.Background(), rootFixture(), scopeFixture(), resultrepo.Limits{}},
		{context.Background(), rootFixture(), scopeFixture(), resultrepo.Limits{
			Results:     resultrepo.MaxResults + 1,
			ResultBytes: resultrepo.MaxResultBytes,
			TotalBytes:  resultrepo.MaxTotalBytes,
		}},
		{context.Background(), rootFixture(), scopeFixture(), resultrepo.Limits{
			Results:     1,
			ResultBytes: resultrepo.MaxResultBytes + 1,
			TotalBytes:  resultrepo.MaxTotalBytes,
		}},
		{context.Background(), rootFixture(), scopeFixture(), resultrepo.Limits{
			Results:     1,
			ResultBytes: 4,
			TotalBytes:  3,
		}}, {context.Background(), rootFixture(), scopeFixture(), resultrepo.Limits{
			Results:     1,
			ResultBytes: 4,
			TotalBytes:  resultrepo.MaxTotalBytes + 1,
		}},
		{context.Background(), journal.Root{}, scopeFixture(), resultrepo.TextLimits()},
	}
	for n, c := range cases {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			if m, err := New(c.ctx, c.root, c.scope, c.limits); m != nil || !errors.Is(err, resultrepo.Invalid) {
				t.Fatal("invalid constructor", err)
			}
		})
	}
	var m *Store
	if receipt, err := m.RetainResult(context.Background(), requestFixture()); receipt != nil || !errors.Is(err, resultrepo.Invalid) {
		t.Fatal("nil store accepted", err)
	}
	if receipt, err := new(Store).RetainResult(context.Background(), requestFixture()); receipt != nil || !errors.Is(err, resultrepo.Unavailable) {
		t.Fatal("zero store accepted", err)
	}
}

// These journeys use the actual lifecycle owner, actual browser adapter and
// production byte retention. Exchange/journal are CPU doubles, not native/live
// provider, durable-filesystem or process-restart evidence.
type clockFixture struct{}

func (clockFixture) NowMillis() uint64 { return 10 }

type exchangeFixture struct {
	calls []browser.Command
}

func (e *exchangeFixture) Exchange(_ context.Context, c browser.Command) (browser.Reply, error) {
	e.calls = append(e.calls, c)
	switch r := c.(type) {
	case browser.PrepareCommand:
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
		return browser.PreparedReply{
			Saved:     saved,
			Readiness: "ready",
			Binding: turn.Binding{
				Reservation: r.Lease,
				Document: turn.Document{
					ProviderState:      turn.ProviderState(state),
					ViewID:             "view",
					ViewGeneration:     r.Lease.Generation,
					DocumentGeneration: r.Lease.Generation,
					ConversationID:     cid,
				},
			},
		}, nil
	case browser.VerifySendCommand:
		return browser.VerifiedReply{Verification: browser.SendVerification{
			Binding:            r.Binding,
			Pinned:             r.Requested,
			Required:           r.Required,
			Observed:           fixtureFacts(r.Requested),
			PreviousUserTurnID: r.PreviousUserTurnID,
			PreviousReplyID:    r.PreviousReplyID,
			IntentDigest:       r.IntentDigest,
			EvidenceID:         "proof-" + r.Binding.Reservation.Identity.OperationID,
		}}, nil
	case browser.SendCommand:
		return browser.SentReply{
			Binding:        r.Binding,
			VerificationID: r.Verification.EvidenceID,
			Status:         "submitted",
		}, nil
	case browser.ObserveCommand:
		suffix := r.Binding.Reservation.Identity.TurnID
		event := browser.Observation{
			Binding:          r.Binding,
			Sequence:         r.AfterSequence + 1,
			ObservedAtMillis: 2,
			UserTurnID:       "user-" + suffix,
			ReplyID:          "reply-" + suffix,
		}
		switch r.AfterSequence {
		case 0:
			event.Kind = "accepted"
			if r.Binding.Document.ProviderState == "home" {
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
			return browser.ObserveResponse{}, nil
		}
		return browser.ObserveResponse{Events: []browser.Observation{event}}, nil
	}
	return nil, errors.New("unexpected CPU command")
}

type journalFixture struct {
	revision uint64
	writes   []repoport.JournalWrite
}

func (*journalFixture) OpenJournal(_ context.Context, s journal.Scope) (*repoport.JournalHead, error) {
	return &repoport.JournalHead{
		Scope: s,
		Root:  rootFixture(),
	}, nil
}

func (j *journalFixture) CommitJournal(_ context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	if w.PreviousRevision != j.revision {
		return nil, errors.New("fixture revision")
	}
	j.revision = w.Revision
	j.writes = append(j.writes, w)
	return &repoport.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*journalFixture) RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

const deadline = 1000000

func serviceFixture(t *testing.T, limits resultrepo.Limits) (*lifecyclecap.Capability, *Store, *exchangeFixture, *journalFixture, conversation.Input) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	memory, err := New(ctx, rootFixture(), scopeFixture(), limits)
	if err != nil {
		t.Fatal(err)
	}
	exchange, records := &exchangeFixture{}, &journalFixture{}
	adapter, err := browserclient.New(ctx, browserclient.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}, exchange, clockFixture{})
	if err != nil {
		t.Fatal(err)
	}
	routes := &pages{Browser: adapter}
	service, err := lifecyclecap.New(ctx, scopeFixture(), lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          records,
		Browser:          routes,
		Results:          memory,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[service] = routes
	input := conversation.Input{
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
			Mode:   true,
		},
		Binding: bindingFixture(),
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "account",
			ModelID:   "cheap",
			Effort:    "low",
			Mode:      "standard",
		},
		Prompt: "private fixture prompt",
	}
	return service, memory, exchange, records, input
}

func finishFixture(t *testing.T, c capabilityport.LiveConversation) {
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
	if resultrepo.TextLimits().ResultBytes != lifecyclecap.OutputBytesLimit {
		t.Fatal("retention text bound differs from owner")
	}
	service, memory, exchange, records, input := serviceFixture(t, resultrepo.TextLimits())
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
	if err != nil || nextBinding.Document.ConversationID != "saved-conversation" || firstBinding.Document.ConversationID != "" || nextBinding.Reservation.Generation != firstBinding.Reservation.Generation+1 {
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
	activity, err := json.Marshal(records.writes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(activity), input.Prompt) || strings.Contains(string(activity), "stored lifecycle answer") {
		t.Fatal("private bytes persisted in journal/Activity")
	}
	sends := 0
	for _, command := range exchange.calls {
		if send, ok := command.(browser.SendCommand); ok {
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
	service, memory, exchange, _, input := serviceFixture(t, resultrepo.Limits{
		Results:     1,
		ResultBytes: resultrepo.MaxResultBytes,
		TotalBytes:  resultrepo.MaxResultBytes,
	})
	old := requestFixture()
	old.Binding.OperationID = "occupied-operation"
	old.Binding.TurnID = "occupied-turn"
	if _, err := memory.RetainResult(context.Background(), old); err != nil {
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
	if err := c.Observe(ctx, deadline); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("storage failure became known result", err)
	}
	if got, err := c.Result(ctx); got != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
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

func fixtureFacts(s selection.Selection) selection.Facts {
	known := func(v string) selection.ControlFact {
		if v == "" {
			return selection.ControlFact{}
		}
		return selection.ControlFact{
			Value:   v,
			Literal: "visible-" + v,
			Source:  "public-control",
		}
	}
	return selection.Facts{
		Model:            known(s.ModelID),
		Effort:           known(s.Effort),
		Mode:             known(s.Mode),
		Connector:        known(s.ConnectorID),
		ObservedAtMillis: 9,
	}
}

func TestMemoryRetainsAndComparesCompleteConversationMetadata(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := requestFixture()
	s := selection.Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: "account",
		ModelID:   "model",
		Effort:    "low",
	}
	f := (selection.Facts{
		Model: selection.ControlFact{
			Value:   "model",
			Literal: "Model",
			Source:  selection.FactPublicControl,
		},
		ObservedAtMillis: 1,
	}).Projection()
	r.Conversation = conversation.Retained{
		ProviderConversationID: "conversation",
		ProviderUserTurnID:     "user",
		ProviderReplyID:        "reply",
		Requested:              s,
		Observed:               f,
		Complete:               true,
		Evidence: selection.Evidence{
			Requested:         s,
			Admitted:          s,
			Observed:          f,
			ResolutionSource:  "unknown",
			AdmissionSource:   "chat-policy",
			ObservationSource: "field-facts",
			PinnedSource:      "configured-pinned-scope",
			EvidenceID:        "evidence",
		},
	}
	m, err := New(ctx, rootFixture(), journal.Scope{
		ProfileID:         r.Binding.ProfileID,
		BackendGeneration: r.Binding.BackendGeneration,
	}, resultrepo.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.RetainResult(ctx, r)
	if err != nil || first.Conversation != r.Conversation {
		t.Fatal("metadata not retained", err)
	}
	first.Conversation.ProviderReplyID = "mutated-return"
	again, err := m.RetainResult(ctx, r)
	if err != nil || again.Conversation != r.Conversation {
		t.Fatal("returned receipt aliases store", err)
	}
	for _, mutate := range []func(*repoport.RetainResultParams){
		func(x *repoport.RetainResultParams) { x.Conversation.ProviderReplyID = "changed-reply" },
		func(x *repoport.RetainResultParams) { x.Conversation.Evidence.EvidenceID = "changed-evidence" },
		func(x *repoport.RetainResultParams) { x.Conversation = conversation.Retained{} },
	} {
		changed := r
		mutate(&changed)
		if _, err := m.RetainResult(ctx, changed); !errors.Is(err, resultrepo.Conflict) {
			t.Fatal("changed metadata reused exact receipt", err)
		}
	}
	changed := r
	changed.Binding.OperationID = "new-result"
	changed.Conversation.Complete = false
	if _, err := m.RetainResult(ctx, changed); !errors.Is(err, resultrepo.Invalid) {
		t.Fatal("invalid metadata retained", err)
	}
	if len(m.entries) != 1 {
		t.Fatal("refusal changed store")
	}
}

// pages keeps the route that each owner's browser was last asked to prepare.
type pages struct {
	clientport.Browser
	last turn.Binding
}

func (p *pages) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	reply, err := p.Browser.Prepare(r)
	if reply != nil {
		p.last = reply.Binding
	}
	return reply, err
}

var pagesOf = map[*lifecyclecap.Capability]*pages{}

func prepareOn(s *lifecyclecap.Capability, ctx context.Context, deadline uint64) (*turn.Binding, error) {
	if _, err := s.PrepareNext(ctx, deadline); err != nil {
		return nil, err
	}
	page := pagesOf[s].last
	return &page, nil
}

func createOn(s *lifecyclecap.Capability, ctx context.Context, input conversation.Input) (capabilityport.LiveConversation, error) {
	return s.Create(ctx, input)
}

func followOn(s *lifecyclecap.Capability, ctx context.Context, previous capabilityport.LiveConversation, input conversation.Input) (capabilityport.LiveConversation, error) {
	return s.Follow(ctx, capabilityport.FollowParams{
		Previous: previous,
		Input:    input,
	})
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capabilityport.LiveConversation, resultID string) error {
	return c.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  *c.Admission(),
		ResultID: resultID,
	})
}
