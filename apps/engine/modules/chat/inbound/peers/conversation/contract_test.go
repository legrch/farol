package conversation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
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

type browser struct{ sends, verifies int }

func (b *browser) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	return &client.PrepareResponse{Saved: false, Readiness: client.Ready, Binding: domainbrowser.Binding{ProviderState: domainbrowser.ProviderHome, Lease: r.Lease, ViewID: "view", ViewGeneration: 1, DocumentGeneration: 1, ConversationID: ""}}, nil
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

// A handle without a turn refuses, and another owner's admission is not taken.
func TestFacadeRefusesForgedAndCrossOwnerHandles(t *testing.T) {
	f, _, i := fixture(t)
	ctx := context.Background()
	err := (&conversation.Handle{}).Confirm(ctx, func() bool { return true })
	var failure *conversation.Failure
	if !errors.As(err, &failure) || failure.Retry != "never" || failure.Source != "chat-conversation" {
		t.Fatalf("failure=%+v", failure)
	}
	intent, err := f.AdmitReadIntent(ctx, i.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := fixture(t)
	if _, err := promote(ctx, other, intent, i); err == nil {
		t.Fatal("cross owner intent accepted")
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

func TestFacadeRefusesTypedNilServiceLikeAMissingOne(t *testing.T) {
	var missing *lifecycle.Service
	f, ctx := conversation.New(lifecycle.For(missing)), context.Background()
	authorization := func(context.Context, *conversation.SendCurrent) error { return nil }
	for name, call := range map[string]func() error{
		"staged": func() error {
			_, err := f.StageReadIntent(ctx, &conversation.ReadIntent{}, conversation.Input{}, authorization)
			return err
		},
		"admit":    func() error { _, err := f.AdmitReadIntent(ctx, conversation.Binding{}, "digest"); return err },
		"withdraw": func() error { return f.WithdrawReadIntent(ctx, &conversation.ReadIntent{}) },
	} {
		var failure *conversation.Failure
		if err := call(); !errors.As(err, &failure) || failure.Code != string(domainlifecycle.Invalid) || failure.Source != "chat-conversation" {
			t.Fatal(name, err)
		}
	}
}
