package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
)

// Source-only facade/adapter fixture. There is no endpoint/browser/provider/native
// storage, and emitting valid text frames is not full Codex client qualification.
// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = domainjournal.Root{Device: 1, Inode: 3, OwnerUID: 501}

// published is a valid publication under the journal's root.
func published() domainjournal.ResultPublication {
	storage := chatRoot
	storage.Inode++
	return domainjournal.ResultPublication{Version: 1, Root: chatRoot, StorageRoot: storage, Digest: [32]byte{1}, EncodedBytes: 1024}
}

type journal struct{ revision uint64 }

func (*journal) OpenFresh(_ context.Context, s domainjournal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s, Root: chatRoot}, nil
}
func (j *journal) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	if w.PreviousRevision != j.revision {
		return nil, errors.New("fixture revision")
	}
	j.revision = w.Revision
	return &repo.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*journal) Retire(context.Context, domainjournal.RetirementWrite) (*domainjournal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type results struct{ text string }

func (r *results) Retain(_ context.Context, w store.RetainRequest) (*store.RetainReceipt, error) {
	r.text = string(w.Payload)
	return &store.RetainReceipt{Binding: w.Binding, Result: w.Result, Bytes: len(w.Payload), Conversation: w.Conversation, Publication: published()}, nil
}

// No case here reads a result back or fences the store.
func (*results) Read(context.Context, store.ResultRead) (*store.RetainRequest, error) {
	panic("unused fixture capability")
}
func (*results) Fence(context.Context) error { panic("unused fixture capability") }

type browser struct {
	sends, verifies  int
	ownerRequired    bool
	entered, release chan struct{}
}

func (b *browser) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	readiness := client.Ready
	if b.ownerRequired {
		readiness = client.OwnerRequired
	}
	return &client.PrepareResponse{Saved: false, Readiness: readiness, Binding: domainbrowser.Binding{ProviderState: domainbrowser.ProviderHome, Lease: r.Lease, ViewID: "view", ViewGeneration: 1, DocumentGeneration: 1, ConversationID: ""}}, nil
}
func (b *browser) VerifySend(r domainbrowser.VerifySendRequest) (*domainbrowser.SendVerification, error) {
	b.verifies++
	return &domainbrowser.SendVerification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: fixtureFacts(r.Requested), IntentDigest: r.IntentDigest, EvidenceID: "witness"}, nil
}
func (b *browser) Send(r client.SendRequest) (*client.SendResponse, error) {
	b.sends++
	return &client.SendResponse{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: client.Submitted}, nil
}
func (b *browser) Observe(r domainbrowser.ObserveRequest) (*domainbrowser.ObserveResponse, error) {
	if r.AfterSequence == 2 && b.entered != nil {
		close(b.entered)
		<-b.release
	}
	event := domainbrowser.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, UserTurnID: "user", ReplyID: "reply"}
	switch r.AfterSequence {
	case 0:
		event.Kind = domainbrowser.Accepted
		event.ProviderConversationID = "conversation"
	case 1:
		event.Kind = domainbrowser.AnswerDelta
		event.SegmentID = "block"
		event.Text = "<answer>\nline two"
	case 2:
		event.Kind = domainbrowser.Completed
	case 3:
		event.Kind = domainbrowser.Quiescent
	default:
		return &domainbrowser.ObserveResponse{}, nil
	}
	return &domainbrowser.ObserveResponse{Events: []domainbrowser.Observation{event}}, nil
}
func (*browser) Cancel(client.CancelRequest) (*client.CancelResponse, error)    { panic("unused") }
func (*browser) Dispose(client.DisposeRequest) (*client.DisposeResponse, error) { panic("unused") }
func fixture(t *testing.T) (*conversation.Facade, *browser, conversation.Input) {
	t.Helper()
	b := &browser{}
	s, err := lifecycle.New(context.Background(), domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, lifecycle.Dependencies{Gate: gate.New(), Journal: &journal{}, Browser: b, Results: &results{}, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	i := conversation.Input{Required: conversation.RequiredControls{Model: true, Effort: true}, Binding: conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 31, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 2}, Selection: conversation.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low"}, Prompt: "fixture input"}
	return conversation.New(lifecycle.For(s)), b, i
}
func TestFacadeServesIncrementalFramesAndExactOwnerBinding(t *testing.T) {
	f, b, i := fixture(t)
	ctx := context.Background()
	h, err := f.Create(ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := f.PrepareNext(ctx, 100)
	if err != nil || prepared.Binding != i.Binding {
		t.Fatalf("caller authority lost %+v %v", prepared, err)
	}
	if err := h.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	early, err := h.Events(ctx, 0)
	if err != nil || len(early) != 4 || early[3].Type != "response.output_text.delta" {
		t.Fatalf("early=%+v %v", early, err)
	}
	var delta struct {
		Delta string `json:"delta"`
	}
	if json.Unmarshal(early[3].JSON, &delta) != nil || delta.Delta != "<answer>\nline two" {
		t.Fatal("escaped text corrupted")
	}
	if err := h.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	r, err := h.Result(ctx)
	if err != nil || !r.Complete || r.Phase != "result-ready" || r.Requested != i.Selection || r.Observed.Model.Value != i.Selection.ModelID || r.Observed.Model.Source != "public-control" || r.Binding != i.Binding || r.Acknowledged {
		t.Fatalf("result=%+v %v", r, err)
	}
	frames, err := h.Events(ctx, 0)
	if err != nil || len(frames) != 8 || frames[7].Type != "response.completed" {
		t.Fatalf("frames=%+v %v", frames, err)
	}
	for _, frame := range frames {
		if _, err := h.AcknowledgeFrame(ctx, frame.Sequence); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.Result(ctx); err != nil || b.sends != 1 || b.verifies != 1 {
		t.Fatal("reads resent")
	}
	if err := h.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Acknowledge(ctx, r.ResultID); err != nil {
		t.Fatal(err)
	}
	if err := h.WithState(ctx, func(s conversation.State) error {
		if s.Phase != "delivered" || s.Binding != i.Binding {
			t.Fatalf("state=%+v", s)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func TestFacadeRefusesForgedAndCrossOwnerHandles(t *testing.T) {
	f, _, i := fixture(t)
	h, err := f.Create(context.Background(), i)
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := fixture(t)
	if _, err := other.Follow(context.Background(), h, i); err == nil {
		t.Fatal("cross owner handle accepted")
	}
	err = (&conversation.Handle{}).Send(context.Background(), 100)
	var failure *conversation.Failure
	if !errors.As(err, &failure) || failure.Retry != "never" || failure.Source != "chat-conversation" {
		t.Fatalf("failure=%+v", failure)
	}
}
func TestATurnThatAwaitsItsOwnerNeverSends(t *testing.T) {
	f, b, i := fixture(t)
	b.ownerRequired = true
	ctx := context.Background()
	h, err := f.Create(ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.Send(ctx, 100); err == nil || b.sends != 0 || b.verifies != 0 {
			t.Fatal("await-owner sent")
		}
	}
}

func TestUsefulModelConsumerDeltaBeforeBarrierReleasesTerminal(t *testing.T) {
	f, b, i := fixture(t)
	ctx := context.Background()
	h, err := f.Create(ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	b.entered, b.release = make(chan struct{}), make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(b.release) })
	done := make(chan error, 1)
	go func() { done <- h.Observe(ctx, 100) }()
	<-b.entered
	// The production facade sees previously committed useful output
	// while the external provider has NOT generated its terminal event. No future
	// result is injected after the service and no timer dribbles a final string.
	frames, err := h.Events(ctx, 0)
	if err != nil || len(frames) != 4 {
		t.Fatalf("consumer frames=%+v %v", frames, err)
	}
	if frames[3].Type != "response.output_text.delta" || !strings.Contains(string(frames[3].JSON), "line two") {
		t.Fatalf("useful delta=%q", frames[3].JSON)
	}
	for _, frame := range frames {
		if frame.Type == "response.completed" {
			t.Fatal("terminal escaped barrier")
		}
	}
	if _, err := h.Result(ctx); err == nil {
		t.Fatal("future durable result invented")
	}
	release.Do(func() { close(b.release) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	result, err := h.Result(ctx)
	if err != nil || !result.Complete || result.Acknowledged || b.sends != 1 {
		t.Fatalf("released result=%+v %v", result, err)
	}
}

func fixtureFacts(s selection.Selection) selection.Facts {
	known := func(v string) selection.ControlFact {
		if v == "" {
			return selection.ControlFact{}
		}
		return selection.ControlFact{Value: v, Literal: "visible-" + v, Source: selection.FactPublicControl}
	}
	return selection.Facts{Model: known(s.ModelID), Effort: known(s.Effort), Mode: known(s.Mode), Connector: known(s.ConnectorID), ObservedAtMillis: 9}
}

func assertConversationFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *conversation.Failure
	if !errors.As(err, &failure) || failure.Code != code || failure.Source != "chat-conversation" || failure.Retry != "never" {
		t.Fatalf("failure=%+v err=%v", failure, err)
	}
}

// Source-only facade witnesses reuse the pure contract doubles. No native,
// filesystem, browser, provider, wire/UI or package behavior is claimed.
type followStateJournal struct {
	journal
	loseRelease bool
}

func (j *followStateJournal) Commit(ctx context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	receipt, err := j.journal.Commit(ctx, w)
	if j.loseRelease && w.Entry.Kind == "release" {
		return nil, nil
	}
	return receipt, err
}

func followStateFacade(t *testing.T) (*conversation.Facade, *browser, *followStateJournal, *results, conversation.Input) {
	t.Helper()
	b, j, retained := &browser{}, &followStateJournal{}, &results{}
	s, err := lifecycle.New(context.Background(), domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, lifecycle.Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: retained, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	i := conversation.Input{Required: conversation.RequiredControls{Model: true, Effort: true}, Binding: conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 31, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 2}, Selection: conversation.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low"}, Prompt: "fixture input"}
	return conversation.New(lifecycle.For(s)), b, j, retained, i
}

func TestFacadeFollowStateMapsReadinessWithoutWritesOrSend(t *testing.T) {
	for _, ackFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "ack-first", false: "settlement-first"}[ackFirst], func(t *testing.T) {
			f, b, j, retained, i := followStateFacade(t)
			ctx := context.Background()
			h, err := f.Create(ctx, i)
			if err != nil {
				t.Fatal(err)
			}
			read := func(handle *conversation.Handle, want [5]bool) conversation.State {
				t.Helper()
				revision, sends, verifies, text := j.revision, b.sends, b.verifies, retained.text
				var state conversation.State
				if err := handle.WithState(ctx, func(s conversation.State) error { state = s; return nil }); err != nil {
					t.Fatal(err)
				}
				got := [5]bool{state.HasResult, state.DeliveryAcknowledged, state.LifecycleSettled, state.Released, state.FollowReady}
				if got != want || state.Requested != i.Selection {
					t.Fatalf("state=%+v flags=%v want=%v", state, got, want)
				}
				if j.revision != revision || b.sends != sends || b.verifies != verifies || retained.text != text {
					t.Fatal("WithState wrote, sent or changed retained result")
				}
				return state
			}
			if read(h, [5]bool{}).Prepared {
				t.Fatal("queued handle prepared")
			}
			if _, err := f.PrepareNext(ctx, 100); err != nil {
				t.Fatal(err)
			}
			if !read(h, [5]bool{}).Prepared {
				t.Fatal("prepared handle lost existing state")
			}
			if err := h.Send(ctx, 100); err != nil {
				t.Fatal(err)
			}
			read(h, [5]bool{})
			for n := 0; n < 3; n++ {
				if err := h.Observe(ctx, 100); err != nil {
					t.Fatal(err)
				}
				read(h, [5]bool{n == 2, false, false, false, false})
			}
			result, err := h.Result(ctx)
			if err != nil || !result.Complete || result.Text != "<answer>\nline two" {
				t.Fatal(result, err)
			}
			ack := func() {
				if err := h.Acknowledge(ctx, result.ResultID); err != nil {
					t.Fatal(err)
				}
			}
			settle := func() {
				if err := h.Observe(ctx, 100); err != nil {
					t.Fatal(err)
				}
			}
			if ackFirst {
				ack()
				read(h, [5]bool{true, true, false, false, false})
				settle()
			} else {
				settle()
				read(h, [5]bool{true, false, true, false, false})
				ack()
			}
			state := read(h, [5]bool{true, true, true, true, true})
			if state.Prepared || state.Binding != i.Binding || state.ConversationID != result.ConversationID {
				t.Fatal("existing public state mapping changed", state)
			}
			nextInput := i
			nextInput.Binding.OperationID, nextInput.Binding.TurnID = "next-operation", "next-turn"
			nextInput.Binding.TurnGeneration++
			nextInput.Prompt = "fixture follow-up"
			next, err := f.Follow(ctx, h, nextInput)
			if err != nil {
				t.Fatal(err)
			}
			read(h, [5]bool{true, true, true, true, false})
			read(next, [5]bool{})
			revision := j.revision
			if _, err := f.Follow(ctx, h, nextInput); err != nil || j.revision != revision || b.sends != 1 {
				t.Fatal("exact successor replay changed", err)
			}
			after, err := h.Result(ctx)
			result.Acknowledged, result.Phase = true, "delivered"
			if err != nil || *after != *result || retained.text != result.Text {
				t.Fatal("retained result changed", after, err)
			}
			sentinel := errors.New("consumer inspection failure")
			if err := h.WithState(ctx, func(conversation.State) error { return sentinel }); err != sentinel {
				t.Fatal("consumer error was reclassified", err)
			}
		})
	}
}

func TestFacadeFollowStateUnknownReleaseDoesNotPublish(t *testing.T) {
	f, b, j, retained, i := followStateFacade(t)
	ctx := context.Background()
	h, err := f.Create(ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 4; n++ {
		if err := h.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	j.loseRelease = true
	var failure *conversation.Failure
	if err := h.Acknowledge(ctx, i.Binding.OperationID); !errors.As(err, &failure) || failure.Code != string(lifecycle.Unsettled) {
		t.Fatal("unknown release was accepted", err)
	}
	revision, sends, text := j.revision, b.sends, retained.text
	called := false
	err = h.WithState(ctx, func(conversation.State) error { called = true; return nil })
	if !errors.As(err, &failure) || failure.Code != string(lifecycle.Unsettled) || failure.Retry != "never" || called {
		t.Fatal("unknown owner published readiness", err)
	}
	if j.revision != revision || b.sends != sends || retained.text != text {
		t.Fatal("unknown state read retried or changed retention")
	}
}

// refusedEnqueue queues the allowed turns, then admits one more and refuses the
// write that queues it.
type refusedEnqueue struct {
	journal
	allowed int
}

func (j *refusedEnqueue) Commit(ctx context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	if w.Entry.Kind == "enqueue" {
		if j.allowed == 0 {
			return nil, errors.New("fixture enqueue refusal")
		}
		j.allowed--
	}
	return j.journal.Commit(ctx, w)
}

func TestFacadeCreateReturnsTheHandleOfAnUnqueuedTurn(t *testing.T) {
	_, b, input := fixture(t)
	s, err := lifecycle.New(context.Background(), domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, lifecycle.Dependencies{Gate: gate.New(), Journal: &refusedEnqueue{}, Browser: b, Results: &results{}, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	f := conversation.New(lifecycle.For(s))
	h, err := f.Create(context.Background(), input)
	if h == nil {
		t.Fatal("the admitted turn lost its handle", err)
	}
	assertConversationFailure(t, err, "CHAT_LIFECYCLE_UNSETTLED")
}

func TestFacadeFollowReturnsTheHandleOfAnUnqueuedTurn(t *testing.T) {
	ctx := context.Background()
	_, b, input := fixture(t)
	s, err := lifecycle.New(ctx, domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, lifecycle.Dependencies{Gate: gate.New(), Journal: &refusedEnqueue{allowed: 1}, Browser: b, Results: &results{}, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	f := conversation.New(lifecycle.For(s))
	first, err := f.Create(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := first.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := first.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	result, err := first.Result(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	next := input
	next.Binding.OperationID, next.Binding.TurnID = "next-operation", "next-turn"
	next.Binding.TurnGeneration++
	followed, err := f.Follow(ctx, first, next)
	if followed == nil {
		t.Fatal("the admitted follow-up lost its handle", err)
	}
	assertConversationFailure(t, err, "CHAT_LIFECYCLE_UNSETTLED")
}

func TestFacadeRefusesTypedNilServiceLikeAMissingOne(t *testing.T) {
	var missing *lifecycle.Service
	f, ctx := conversation.New(lifecycle.For(missing)), context.Background()
	authorization := func(context.Context, *conversation.SendCurrent) error { return nil }
	for name, call := range map[string]func() error{
		"create":  func() error { _, err := f.Create(ctx, conversation.Input{}); return err },
		"follow":  func() error { _, err := f.Follow(ctx, nil, conversation.Input{}); return err },
		"prepare": func() error { _, err := f.PrepareNext(ctx, 1); return err },
		"guarded": func() error { _, err := f.CreateAuthorized(ctx, conversation.Input{}, authorization); return err },
		"staged": func() error {
			_, err := f.StageReadIntent(ctx, &conversation.ReadIntent{}, conversation.Input{}, authorization)
			return err
		},
		"retained": func() error {
			_, err := f.ContinueRetainedAuthorized(ctx, nil, "conversation", conversation.Input{}, authorization)
			return err
		},
		"admit": func() error { _, err := f.AdmitReadIntent(ctx, conversation.Binding{}, "digest"); return err },
		"promote": func() error {
			_, err := f.PromoteReadIntent(ctx, &conversation.ReadIntent{}, conversation.Input{})
			return err
		},
		"withdraw": func() error { return f.WithdrawReadIntent(ctx, &conversation.ReadIntent{}) },
	} {
		var failure *conversation.Failure
		if err := call(); !errors.As(err, &failure) || failure.Code != string(lifecycle.Invalid) || failure.Source != "chat-conversation" {
			t.Fatal(name, err)
		}
	}
}
