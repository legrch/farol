package conversation_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
)

// Source-only facade/adapter fixture. There is no endpoint/browser/provider/native
// storage, and emitting valid text frames is not full Codex client qualification.
// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = journal.Root{
	Device:   1,
	Inode:    3,
	OwnerUID: 501,
}

// published is a valid publication under the journal's root.
func published() journal.ResultPublication {
	storage := chatRoot
	storage.Inode++
	return journal.ResultPublication{
		Version:      1,
		Root:         chatRoot,
		StorageRoot:  storage,
		Digest:       [32]byte{1},
		EncodedBytes: 1024,
	}
}

type trail struct {
	revision uint64
}

func (*trail) OpenJournal(_ context.Context, s journal.Scope) (*repoport.JournalHead, error) {
	return &repoport.JournalHead{
		Scope: s,
		Root:  chatRoot,
	}, nil
}
func (j *trail) CommitJournal(_ context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	if w.PreviousRevision != j.revision {
		return nil, errors.New("fixture revision")
	}
	j.revision = w.Revision
	return &repoport.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*trail) RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type results struct {
	text string
}

func (r *results) RetainResult(_ context.Context, w repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	r.text = string(w.Payload)
	return &repoport.RetainReceipt{
		Binding:      w.Binding,
		Result:       w.Result,
		Bytes:        len(w.Payload),
		Conversation: w.Conversation,
		Publication:  published(),
	}, nil
}

// No case here reads a result back or fences the store.
func (*results) ReadResult(context.Context, repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	panic("unused fixture capability")
}
func (*results) FenceResults(context.Context) error { panic("unused fixture capability") }

type tab struct {
	sends    int
	verifies int
}

func (b *tab) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	return &clientport.PrepareResult{
		Saved:     false,
		Readiness: clientport.Ready,
		Binding: turn.Binding{
			Reservation: r.Lease,
			Document: turn.Document{
				ProviderState:      turn.ProviderHome,
				ViewID:             "view",
				ViewGeneration:     1,
				DocumentGeneration: 1,
				ConversationID:     "",
			},
		},
	}, nil
}
func (b *tab) VerifySend(r browser.VerifySendCommand) (*browser.SendVerification, error) {
	b.verifies++
	return &browser.SendVerification{
		Binding:      r.Binding,
		Pinned:       r.Requested,
		Required:     r.Required,
		Observed:     fixtureFacts(r.Requested),
		IntentDigest: r.IntentDigest,
		EvidenceID:   "witness",
	}, nil
}
func (b *tab) Send(r browser.SendCommand) (*clientport.SendResult, error) {
	b.sends++
	return &clientport.SendResult{
		Binding:        r.Binding,
		VerificationID: r.Verification.EvidenceID,
		Status:         clientport.Submitted,
	}, nil
}
func (b *tab) Observe(r browser.ObserveCommand) (*browser.ObserveResponse, error) {
	event := browser.Observation{
		Binding:    r.Binding,
		Sequence:   r.AfterSequence + 1,
		UserTurnID: "user",
		ReplyID:    "reply",
	}
	switch r.AfterSequence {
	case 0:
		event.Kind = browser.Accepted
		event.ProviderConversationID = "conversation"
	case 1:
		event.Kind = browser.AnswerDelta
		event.SegmentID = "block"
		event.Text = "<answer>\nline two"
	case 2:
		event.Kind = browser.Completed
	case 3:
		event.Kind = browser.Quiescent
	default:
		return &browser.ObserveResponse{}, nil
	}
	return &browser.ObserveResponse{Events: []browser.Observation{event}}, nil
}
func fixture(t *testing.T) (*conversationpeer.Server, *tab, conversationpeer.Input) {
	t.Helper()
	b := &tab{}
	s, err := lifecyclecap.New(context.Background(), journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          &trail{},
		Browser:          b,
		Results:          &results{},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	i := conversationpeer.Input{
		Required: conversationpeer.RequiredControls{
			Model:  true,
			Effort: true,
		},
		Binding: conversationpeer.Binding{
			ProfileID:         "profile",
			BackendGeneration: "backend",
			OwnerID:           "owner",
			SessionID:         "session",
			TaskID:            "task",
			TaskEpoch:         31,
			ParticipantID:     "participant",
			TurnID:            "turn",
			OperationID:       "operation",
			TurnGeneration:    2,
		},
		Selection: conversationpeer.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "account",
			ModelID:   "cheap",
			Effort:    "low",
		},
		Prompt: "fixture input",
	}
	return conversationpeer.New(s), b, i
}

// A handle without a turn refuses, and another owner's admission is not taken.
func TestFacadeRefusesForgedAndCrossOwnerHandles(t *testing.T) {
	f, _, i := fixture(t)
	ctx := context.Background()
	err := (&conversationpeer.Handle{}).Confirm(ctx, func() bool { return true })
	var failure conversationpeer.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("failure=%v", err)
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
		return selection.ControlFact{
			Value:   v,
			Literal: "visible-" + v,
			Source:  selection.FactPublicControl,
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

func assertConversationFailure(t *testing.T, err error, code string) {
	t.Helper()
	if !errors.Is(err, conversationpeer.Failure(code)) || err.Error() != code {
		t.Fatalf("err=%v, want %s", err, code)
	}
}

func TestFacadeRefusesTypedNilServiceLikeAMissingOne(t *testing.T) {
	var missing *lifecyclecap.Capability
	f, ctx := conversationpeer.New(missing), context.Background()
	authorization := func(context.Context, *conversationpeer.SendCurrent) error { return nil }
	for name, call := range map[string]func() error{
		"staged": func() error {
			_, err := f.StageReadIntent(ctx, &conversationpeer.ReadIntent{}, conversationpeer.Input{}, authorization)
			return err
		},
		"admit":    func() error { _, err := f.AdmitReadIntent(ctx, conversationpeer.Binding{}, "digest"); return err },
		"withdraw": func() error { return f.WithdrawReadIntent(ctx, &conversationpeer.ReadIntent{}) },
	} {
		if err := call(); !errors.Is(err, conversationpeer.Failure(domain.ErrLifecycleInvalid)) {
			t.Fatal(name, err)
		}
	}
}
