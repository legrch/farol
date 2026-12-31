package browser

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
)

// Strict CPU Exchange around the actual adapter/owner. It does not implement a
// pipe, browser, provider or durable repository, and never validates live routing.
type clockFixture struct{ now uint64 }

func (c *clockFixture) NowMillis() uint64 { return c.now }

type exchangeFixture struct {
	calls    []bridge.Command
	hook     func(context.Context, bridge.Command) (bridge.Reply, error)
	lostSend bool
}

func (e *exchangeFixture) Exchange(ctx context.Context, c bridge.Command) (bridge.Reply, error) {
	e.calls = append(e.calls, c)
	if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
		panic("deadline context missing")
	}
	if e.hook != nil {
		return e.hook(ctx, c)
	}
	return e.answer(c)
}

func (e *exchangeFixture) answer(c bridge.Command) (bridge.Reply, error) {
	switch r := c.(type) {
	case bridge.PrepareCommand:
		cid := "conversation"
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
		return bridge.VerifiedReply{Verification: bridge.Verification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: exchangeFacts(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, EvidenceID: "proof-" + r.Binding.Lease.Identity.OperationID}}, nil
	case bridge.SendCommand:
		if e.lostSend {
			return nil, errors.New("private exchange send diagnostic")
		}
		return bridge.SentReply{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: "submitted"}, nil
	case bridge.ObserveCommand:
		suffix := r.Binding.Lease.Identity.TurnID
		event := bridge.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, ObservedAtMillis: 11, UserTurnID: "user-" + suffix, ReplyID: "reply-" + suffix}
		switch r.AfterSequence {
		case 0:
			event.Kind = "accepted"
			if r.Binding.ProviderState == "home" {
				event.ProviderConversationID = "conversation"
			}
		case 1:
			event.Kind = "answer-delta"
			event.SegmentID = "segment-" + suffix
			event.Text = "fixture output"
		case 2:
			event.Kind = "completed"
		case 3:
			event.Kind = "quiescent"
		default:
			return bridge.ObservedReply{}, nil
		}
		return bridge.ObservedReply{Events: []bridge.Observation{event}}, nil
	case bridge.CancelCommand:
		return bridge.CancelledReply{Binding: r.Binding, Status: "requested"}, nil
	case bridge.DisposeCommand:
		return bridge.DisposedReply{Lease: r.Lease, Confirmed: true}, nil
	}
	panic("unexpected command variant")
}
func leaseFixture() browser.Lease {
	return browser.Lease{Identity: browser.RequestIdentity{ProfileID: "profile", OwnerID: "owner", SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 9007199254740993}, BackendGeneration: "backend", SlotOrdinal: 3, SlotGeneration: 9007199254740995}
}
func bindingFixture() browser.Binding {
	return browser.Binding{ProviderState: browser.ProviderBound, Lease: leaseFixture(), ViewID: "view", ViewGeneration: 9007199254740997, DocumentGeneration: 9007199254740999, ConversationID: "conversation"}
}
func selectionFixture() domainselection.Selection {
	return domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low", Mode: "standard", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
}
func adapterFixture(t *testing.T) (*Adapter, *exchangeFixture, *clockFixture) {
	t.Helper()
	e, c := &exchangeFixture{}, &clockFixture{now: 10}
	a, err := New(context.Background(), Scope{"profile", "backend"}, e, c)
	if err != nil {
		t.Fatal(err)
	}
	return a, e, c
}

const deadline = 1000000
const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func verifyFixture() browser.VerifySendRequest {
	return browser.VerifySendRequest{Required: domainselection.RequiredControls{Model: true, Effort: true, Mode: true, Connector: true}, Binding: bindingFixture(), Requested: selectionFixture(), PreviousUserTurnID: "previous-user", PreviousReplyID: "previous-reply", IntentDigest: digest, DeadlineMillis: deadline}
}
func sendFixture() client.SendRequest {
	r := verifyFixture()
	return client.SendRequest{Binding: r.Binding, IntentDigest: digest, Prompt: "fixture\ninput", DeadlineMillis: deadline, Verification: browser.SendVerification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: portFacts(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: digest, EvidenceID: "proof-operation"}}
}
func TestSixIndependentValueMappingsPreserveExactGenerationAndIntent(t *testing.T) {
	a, e, _ := adapterFixture(t)
	selection := selectionFixture()
	prepare := client.PrepareRequest{Lease: leaseFixture(), Target: conversation.Target{Required: domainselection.RequiredControls{Model: true, Effort: true, Mode: true, Connector: true}, Mode: conversation.OwnedSaved, ConversationID: "conversation", PreviousUserTurnID: "previous-user", PreviousReplyID: "previous-reply", Selection: selection, Resolution: domainselection.ModelResolution{RequestedAlias: "configured", RequestedExecutor: "farol", RequestedEffort: "", RequestedMode: "standard", Resolved: selection, ConfigSHA256: digest, TranslationID: "default-to-low"}}, DeadlineMillis: deadline}
	reply, err := a.Prepare(prepare)
	if err != nil || reply.Binding.Lease != prepare.Lease || !reply.Saved {
		t.Fatalf("prepare=%+v %v", reply, err)
	}
	command := e.calls[0].(bridge.PrepareCommand)
	if command.DeadlineMillis != deadline || command.Lease.Identity.TurnGeneration != 9007199254740993 || command.Lease.SlotGeneration != 9007199254740995 || command.Target.Resolution.RequestedEffort != "" || command.Target.Resolution.ConfigSHA256 != digest || command.Target.Resolution.Resolved.ModelID != "cheap" || command.Target.Selection.ConnectorGrantID != "grant" || command.Target.PreviousReplyID != "previous-reply" {
		t.Fatal("prepare values lost or coerced")
	}
	proof, err := a.VerifySend(verifyFixture())
	if err != nil || proof.Binding != bindingFixture() || proof.Observed != portFacts(selection) {
		t.Fatalf("proof=%+v %v", proof, err)
	}
	sent, err := a.Send(sendFixture())
	if err != nil || sent.Status != client.Submitted || sent.VerificationID != proof.EvidenceID {
		t.Fatalf("send=%+v %v", sent, err)
	}
	s := e.calls[2].(bridge.SendCommand)
	if s.Prompt != "fixture\ninput" || s.Verification.PreviousUserTurnID != "previous-user" || s.Binding.DocumentGeneration != 9007199254740999 || s.IntentDigest != digest {
		t.Fatal("send mapping changed exact values")
	}
	observed, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), DeadlineMillis: deadline})
	if err != nil || len(observed.Events) != 1 || observed.Events[0].Binding != bindingFixture() || observed.Events[0].Sequence != 1 {
		t.Fatalf("observe=%+v %v", observed, err)
	}
	o := e.calls[3].(bridge.ObserveCommand)
	if o.Limit != browser.MaxObserveEvents || o.AfterSequence != 0 || o.DeadlineMillis != deadline {
		t.Fatal("observe bound/default mapping lost")
	}
	cancelled, err := a.Cancel(client.CancelRequest{Binding: bindingFixture(), DeadlineMillis: deadline})
	if err != nil || cancelled.Status != client.CancelRequested {
		t.Fatal(err)
	}
	disposed, err := a.Dispose(client.DisposeRequest{Lease: leaseFixture(), DeadlineMillis: deadline})
	if err != nil || !disposed.Confirmed || disposed.Lease != leaseFixture() {
		t.Fatal(err)
	}
	if len(e.calls) != 6 {
		t.Fatal("unexpected exchange calls")
	}
}
func TestInvalidInputRefusesBeforeExchange(t *testing.T) {
	cases := map[string]func(*Adapter) error{
		"profile": func(a *Adapter) error {
			r := sendFixture()
			r.Binding.Lease.Identity.ProfileID = "other"
			_, err := a.Send(r)
			return err
		},
		"backend": func(a *Adapter) error {
			r := client.DisposeRequest{Lease: leaseFixture(), DeadlineMillis: deadline}
			r.Lease.BackendGeneration = "other"
			_, err := a.Dispose(r)
			return err
		},
		"ordinal": func(a *Adapter) error {
			r := client.DisposeRequest{Lease: leaseFixture(), DeadlineMillis: deadline}
			r.Lease.SlotOrdinal = 6
			_, err := a.Dispose(r)
			return err
		},
		"generation": func(a *Adapter) error {
			r := client.CancelRequest{Binding: bindingFixture(), DeadlineMillis: deadline}
			r.Binding.DocumentGeneration = 0
			_, err := a.Cancel(r)
			return err
		},
		"target": func(a *Adapter) error {
			_, err := a.Prepare(client.PrepareRequest{Lease: leaseFixture(), DeadlineMillis: deadline})
			return err
		},
		"digest": func(a *Adapter) error {
			r := verifyFixture()
			r.IntentDigest = "raw"
			_, err := a.VerifySend(r)
			return err
		},
		"proof": func(a *Adapter) error {
			r := sendFixture()
			r.Verification.Binding.ViewGeneration++
			_, err := a.Send(r)
			return err
		},
		"prompt-size": func(a *Adapter) error {
			r := sendFixture()
			r.Prompt = strings.Repeat("x", MaxPromptBytes+1)
			_, err := a.Send(r)
			return err
		},
		"prompt-utf8": func(a *Adapter) error {
			r := sendFixture()
			r.Prompt = string([]byte{255})
			_, err := a.Send(r)
			return err
		},
		"ids": func(a *Adapter) error {
			r := verifyFixture()
			r.PreviousReplyID = ""
			_, err := a.VerifySend(r)
			return err
		},
		"limit": func(a *Adapter) error {
			_, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), Limit: 129, DeadlineMillis: deadline})
			return err
		},
		"sequence": func(a *Adapter) error {
			_, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), AfterSequence: math.MaxUint64, DeadlineMillis: deadline})
			return err
		},
		"expired":       func(a *Adapter) error { r := sendFixture(); r.DeadlineMillis = 10; _, err := a.Send(r); return err },
		"zero-deadline": func(a *Adapter) error { r := sendFixture(); r.DeadlineMillis = 0; _, err := a.Send(r); return err },
		"overflow-deadline": func(a *Adapter) error {
			r := sendFixture()
			r.DeadlineMillis = math.MaxUint64
			_, err := a.Send(r)
			return err
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			if err := run(a); err == nil || len(e.calls) != 0 {
				t.Fatalf("invalid request exchanged: %v calls=%d", err, len(e.calls))
			}
		})
	}
}
func TestLateLostAndMalformedSendRepliesAreUnknownWithoutRetry(t *testing.T) {
	for _, fault := range []string{"error", "nil", "type", "pointer", "binding", "proof", "status", "code", "late", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e, c := &exchangeFixture{}, &clockFixture{now: 10}
			a, err := New(ctx, Scope{"profile", "backend"}, e, c)
			if err != nil {
				t.Fatal(err)
			}
			e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
				r := cmd.(bridge.SendCommand)
				reply := bridge.SentReply{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: "submitted"}
				switch fault {
				case "error":
					return nil, errors.New("private raw transport diagnostic")
				case "nil":
					return nil, nil
				case "type":
					return bridge.DisposedReply{}, nil
				case "pointer":
					return &reply, nil
				case "binding":
					reply.Binding.ViewGeneration++
				case "proof":
					reply.VerificationID = "other"
				case "status":
					reply.Status = "guessed"
				case "code":
					reply.Code = "private raw diagnostic"
				case "late":
					c.now = deadline
				case "cancel":
					cancel()
				}
				return reply, nil
			}
			result, err := a.Send(sendFixture())
			if result != nil || err != Unsettled || len(e.calls) != 1 || strings.Contains(err.Error(), "private") {
				t.Fatalf("result=%+v err=%v calls=%d", result, err, len(e.calls))
			}
		})
	}
}
func TestVerificationAndPreparationRejectCrossedEvidence(t *testing.T) {
	for _, fault := range []string{"account", "effort", "mode", "connector", "grant", "digest", "user", "reply", "document", "evidence"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
				r := cmd.(bridge.VerifySendCommand)
				v := bridge.Verification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: exchangeFacts(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, EvidenceID: "proof"}
				switch fault {
				case "account":
					v.Pinned.AccountID = "other"
				case "effort":
					v.Observed.Effort.Value = "high"
				case "mode":
					v.Observed.Mode.Value = "pro"
				case "connector":
					v.Observed.Connector.Value = "other"
				case "grant":
					v.Pinned.ConnectorGrantID = "other"
				case "digest":
					v.IntentDigest = strings.Repeat("b", 64)
				case "user":
					v.PreviousUserTurnID = "other"
				case "reply":
					v.PreviousReplyID = "other"
				case "document":
					v.Binding.DocumentGeneration++
				case "evidence":
					v.EvidenceID = ""
				}
				return bridge.VerifiedReply{Verification: v}, nil
			}
			if result, err := a.VerifySend(verifyFixture()); result != nil || err != Unsettled || len(e.calls) != 1 {
				t.Fatal("crossed verification accepted")
			}
		})
	}
	for _, fault := range []string{"saved", "cid", "lease", "readiness", "code"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
				r := cmd.(bridge.PrepareCommand)
				b := bindingFromPort(bindingFixture())
				b.Lease = r.Lease
				reply := bridge.PreparedReply{Saved: true, Readiness: "ready", Binding: b}
				switch fault {
				case "saved":
					reply.Saved = false
				case "cid":
					reply.Binding.ConversationID = "other"
				case "lease":
					reply.Binding.Lease.SlotGeneration++
				case "readiness":
					reply.Readiness = "guessed"
				case "code":
					reply.Code = "unclassified error"
				}
				return reply, nil
			}
			r := client.PrepareRequest{Lease: leaseFixture(), Target: conversation.Target{Required: domainselection.RequiredControls{Model: true, Effort: true, Mode: true, Connector: true}, Mode: conversation.OwnedSaved, ConversationID: "conversation", PreviousUserTurnID: "u", PreviousReplyID: "r", Selection: selectionFixture()}, DeadlineMillis: deadline}
			if result, err := a.Prepare(r); result != nil || err != Unsettled {
				t.Fatal("crossed preparation accepted")
			}
		})
	}
}
func TestObserveRejectsBoundsAndCopiesReturnedEvents(t *testing.T) {
	for _, fault := range []string{"binding", "sequence", "kind", "utf8", "text-size", "page-size", "count", "ids", "gap"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
				r := cmd.(bridge.ObserveCommand)
				event := bridge.Observation{Binding: r.Binding, Sequence: 1, Kind: "answer-delta", Text: "x", UserTurnID: "u", ReplyID: "r", SegmentID: "s"}
				reply := bridge.ObservedReply{Events: []bridge.Observation{event}}
				switch fault {
				case "binding":
					reply.Events[0].Binding.Lease.SlotGeneration++
				case "sequence":
					reply.Events[0].Sequence = 2
				case "kind":
					reply.Events[0].Kind = "eval"
				case "utf8":
					reply.Events[0].Text = string([]byte{255})
				case "text-size":
					reply.Events[0].Text = strings.Repeat("x", browser.MaxObserveTextBytes+1)
				case "page-size":
					event.Text = strings.Repeat("x", browser.MaxObserveTextBytes)
					reply.Events = make([]bridge.Observation, 5)
					for n := range reply.Events {
						reply.Events[n] = event
						reply.Events[n].Sequence = uint64(n + 1)
					}
				case "count":
					reply.Events = make([]bridge.Observation, 129)
				case "ids":
					reply.Events[0].ReplyID = strings.Repeat("x", 121)
				case "gap":
					reply.Gap = true
				}
				return reply, nil
			}
			if result, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), DeadlineMillis: deadline}); result != nil || err != Unsettled || len(e.calls) != 1 {
				t.Fatal("malformed observe accepted")
			}
		})
	}
	a, e, _ := adapterFixture(t)
	events := []bridge.Observation{{Binding: bindingFromPort(bindingFixture()), Sequence: 1, Kind: "answer-delta", Text: "original", UserTurnID: "u", ReplyID: "r", SegmentID: "s"}}
	e.hook = func(context.Context, bridge.Command) (bridge.Reply, error) {
		return bridge.ObservedReply{Events: events}, nil
	}
	reply, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), DeadlineMillis: deadline})
	if err != nil {
		t.Fatal(err)
	}
	events[0].Text = "changed"
	events[0].Binding.ViewGeneration++
	if reply.Events[0].Text != "original" || reply.Events[0].Binding != bindingFixture() {
		t.Fatal("reply retained mutable exchange slice")
	}
}

// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = journal.Root{Device: 1, Inode: 3, OwnerUID: 501}

// published is a valid publication under the journal's root.
func published() journal.ResultPublication {
	storage := chatRoot
	storage.Inode++
	return journal.ResultPublication{Version: 1, Root: chatRoot, StorageRoot: storage, Digest: [32]byte{1}, EncodedBytes: 1024}
}

type journalFixture struct {
	revision uint64
	last     repo.JournalEntry
}

func (*journalFixture) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s, Root: chatRoot}, nil
}
func (j *journalFixture) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	// A cancel may take the place of the pending entry written last.
	if replaces := w.Entry.Kind == "cancel" && w.Revision == j.revision; w.PreviousRevision != j.revision && !replaces {
		return nil, errors.New("fixture revision")
	}
	j.revision, j.last = w.Revision, w.Entry
	return &repo.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*journalFixture) Retire(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type resultFixture struct {
	mu    sync.Mutex
	calls int
}

func (r *resultFixture) Retain(_ context.Context, w store.RetainRequest) (*store.RetainReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return &store.RetainReceipt{Binding: w.Binding, Result: w.Result, Bytes: len(w.Payload), Conversation: w.Conversation, Publication: published()}, nil
}

// No case here reads a result back or fences the store.
func (*resultFixture) Read(context.Context, store.ResultRead) (*store.RetainRequest, error) {
	panic("unused fixture capability")
}
func (*resultFixture) Fence(context.Context) error { panic("unused fixture capability") }

func serviceFixture(t *testing.T) (*lifecycle.Capability, *exchangeFixture, *resultFixture, conversation.Input) {
	t.Helper()
	a, e, _ := adapterFixture(t)
	retained := &resultFixture{}
	s, i := ownerOver(t, a, &journalFixture{}, retained)
	return s, e, retained, i
}

func ownerOver(t *testing.T, b client.Browser, written *journalFixture, retained *resultFixture) (*lifecycle.Capability, conversation.Input) {
	t.Helper()
	routes := &pages{Browser: b}
	s, err := lifecycle.New(context.Background(), journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, lifecycle.Dependencies{Gate: gate.New(), Journal: written, Browser: routes, Results: retained, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[s] = routes
	i := conversation.Input{Required: domainselection.RequiredControls{Model: true, Effort: true, Mode: true, Connector: true}, Binding: turn.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 17, ParticipantID: "participant", TurnID: "turn-1", OperationID: "operation-1", TurnGeneration: 1}, Selection: selectionFixture(), Prompt: "fixture input"}
	return s, i
}
func TestActualLifecycleUsesAdapterForSameConversationAndNoLostSendRetry(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "followup", true: "lost-send"}[lost], func(t *testing.T) {
			s, e, r, i := serviceFixture(t)
			ctx := context.Background()
			c, err := createOn(s, ctx, i)
			if err != nil {
				t.Fatal(err)
			}
			binding, err := prepareOn(s, ctx, deadline)
			if err != nil {
				t.Fatal(err)
			}
			e.lostSend = lost
			if err := c.Send(ctx, deadline); err != nil {
				t.Fatal(err)
			}
			if lost {
				result, err := c.Result(ctx)
				if err != nil || result.Outcome != "unknown" {
					t.Fatal("lost reply became known")
				}
				if err := c.Send(ctx, deadline); err == nil {
					t.Fatal("lost Send retried")
				}
				if len(e.calls) != 3 {
					t.Fatal("unexpected exchange after lost Send")
				}
				return
			}
			for n := 0; n < 3; n++ {
				if err := c.Observe(ctx, deadline); err != nil {
					t.Fatal(err)
				}
			}
			result, err := c.Result(ctx)
			if err != nil || !result.Complete {
				t.Fatal(err)
			}
			if err := acknowledgeOn(ctx, c, result.ResultID); err != nil {
				t.Fatal(err)
			}
			if err := c.Observe(ctx, deadline); err != nil {
				t.Fatal(err)
			}
			nextInput := i
			nextInput.Binding.TurnID = "turn-2"
			nextInput.Binding.OperationID = "operation-2"
			nextInput.Binding.TurnGeneration++
			next, err := followOn(s, ctx, c, nextInput)
			if err != nil {
				t.Fatal(err)
			}
			nextBinding, err := prepareOn(s, ctx, deadline)
			if err != nil || nextBinding.ConversationID != "conversation" || binding.ConversationID != "" || nextBinding.Lease.SlotGeneration != binding.Lease.SlotGeneration+1 {
				t.Fatalf("next=%+v %v", nextBinding, err)
			}
			if err := next.Send(ctx, deadline); err != nil {
				t.Fatal(err)
			}
			for n := 0; n < 3; n++ {
				if err := next.Observe(ctx, deadline); err != nil {
					t.Fatal(err)
				}
			}
			sends := 0
			for _, command := range e.calls {
				if send, ok := command.(bridge.SendCommand); ok {
					sends++
					if sends == 2 && (send.Verification.PreviousUserTurnID != "user-turn-1" || send.Verification.PreviousReplyID != "reply-turn-1") {
						t.Fatal("previous logical IDs lost")
					}
				}
			}
			if sends != 2 || r.calls != 2 {
				t.Fatal("actual owner journey not exercised")
			}
		})
	}
}

// lateBrowser is the actual adapter with a clock that passes the deadline once a
// verification was accepted.
type lateBrowser struct {
	*Adapter
	verified func()
}

func (b lateBrowser) VerifySend(r browser.VerifySendRequest) (*browser.SendVerification, error) {
	proof, err := b.Adapter.VerifySend(r)
	b.verified()
	return proof, err
}

// A command whose time was over before its Exchange was given to nobody: its turn
// ends as not sent and leaves no fence. Time that is over after the Exchange was
// invoked proves nothing.
func TestACommandThatExpiredBeforeItsExchangeWasNotSent(t *testing.T) {
	for _, moment := range []string{"prepare", "verify", "send", "after-send"} {
		t.Run(moment, func(t *testing.T) {
			ctx := context.Background()
			a, e, clock := adapterFixture(t)
			expire := func() { clock.now = deadline }
			late := lateBrowser{a, func() {
				if moment == "send" {
					expire()
				}
			}}
			written := &journalFixture{}
			s, i := ownerOver(t, late, written, &resultFixture{})
			c, err := createOn(s, ctx, i)
			if err != nil {
				t.Fatal(err)
			}
			if moment == "prepare" {
				expire()
				out, err := s.PrepareNext(ctx, deadline)
				if !errors.Is(err, domainlifecycle.Unavailable) || out == nil || *out != i.Binding || len(e.calls) != 0 {
					t.Fatal(out, err, len(e.calls))
				}
				if result, err := c.Result(ctx); err != nil || result.Code != "NOT_DISPATCHED" {
					t.Fatal(result, err)
				}
				// Its page is free for the next turn.
				clock.now = 10
				i.Binding.TaskID, i.Binding.TurnID, i.Binding.OperationID = "task-2", "turn-2", "operation-2"
				if _, err := createOn(s, ctx, i); err != nil {
					t.Fatal(err)
				}
				if next, err := prepareOn(s, ctx, deadline); err != nil || next.Lease.SlotOrdinal != 1 || next.Lease.Identity.TaskID != "task-2" {
					t.Fatal(next, err)
				}
				return
			}
			if _, err := prepareOn(s, ctx, deadline); err != nil {
				t.Fatal(err)
			}
			wantErr, wantCode, wantCalls, wantSends := error(domainlifecycle.Unavailable), "SEND_NOT_SENT", 2, 0
			switch moment {
			case "verify":
				expire()
				wantCalls = 1
			case "after-send":
				wantErr, wantCode, wantCalls, wantSends = nil, "SEND_OUTCOME_UNKNOWN", 3, 1
				answer := e.answer
				e.hook = func(ctx context.Context, command bridge.Command) (bridge.Reply, error) {
					if _, ok := command.(bridge.SendCommand); ok {
						expire()
					}
					return answer(command)
				}
			}
			for n := 0; n < 2; n++ {
				if err := c.Send(ctx, deadline); n == 0 && !errors.Is(err, wantErr) || n == 1 && err == nil {
					t.Fatal(n, err)
				}
				sends := 0
				for _, command := range e.calls {
					if _, ok := command.(bridge.SendCommand); ok {
						sends++
					}
				}
				if len(e.calls) != wantCalls || sends != wantSends {
					t.Fatal("exchanges", len(e.calls), sends)
				}
			}
			result, err := c.Result(ctx)
			if err != nil || result.Code != wantCode || written.last.Kind != "send-settled" || written.last.After.Result.Code != wantCode {
				t.Fatal(result, err, written.last)
			}
		})
	}
}

func TestConstructorRefusesMissingOrEndedComposition(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var typedExchange *exchangeFixture
	var typedClock *clockFixture
	cases := []struct {
		ctx      context.Context
		scope    Scope
		exchange client.Exchange
		clock    Clock
	}{
		{nil, Scope{"profile", "backend"}, &exchangeFixture{}, &clockFixture{}},
		{ctx, Scope{"profile", "backend"}, &exchangeFixture{}, &clockFixture{}},
		{context.Background(), Scope{"", "backend"}, &exchangeFixture{}, &clockFixture{}},
		{context.Background(), Scope{"profile", "backend"}, typedExchange, &clockFixture{}},
		{context.Background(), Scope{"profile", "backend"}, &exchangeFixture{}, typedClock},
	}
	for _, c := range cases {
		if a, err := New(c.ctx, c.scope, c.exchange, c.clock); a != nil || err != Invalid {
			t.Fatal("invalid composition accepted")
		}
	}
}
func TestCancelDisposePreserveUnknownAndNeverFabricateCleanup(t *testing.T) {
	for _, kind := range []string{"cancel", "dispose"} {
		for _, fault := range []string{"binding", "code", "unknown"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				a, e, _ := adapterFixture(t)
				e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
					if r, ok := cmd.(bridge.CancelCommand); ok {
						reply := bridge.CancelledReply{Binding: r.Binding, Status: "unknown"}
						if fault == "binding" {
							reply.Binding.DocumentGeneration++
						}
						if fault == "code" {
							reply.Code = "raw error"
						}
						return reply, nil
					}
					r := cmd.(bridge.DisposeCommand)
					reply := bridge.DisposedReply{Lease: r.Lease, Confirmed: false}
					if fault == "binding" {
						reply.Lease.SlotGeneration++
					}
					if fault == "code" {
						reply.Code = "raw error"
					}
					return reply, nil
				}
				if kind == "cancel" {
					reply, err := a.Cancel(client.CancelRequest{Binding: bindingFixture(), DeadlineMillis: deadline})
					if fault == "unknown" {
						if err != nil || reply.Status != client.CancelUnknown {
							t.Fatal("cancel unknown fabricated terminal")
						}
					} else if reply != nil || err != Unsettled {
						t.Fatal("crossed cancel accepted")
					}
				} else {
					reply, err := a.Dispose(client.DisposeRequest{Lease: leaseFixture(), DeadlineMillis: deadline})
					if fault == "unknown" {
						if err != nil || reply.Confirmed {
							t.Fatal("unconfirmed dispose became cleanup")
						}
					} else if reply != nil || err != Unsettled {
						t.Fatal("crossed dispose accepted")
					}
				}
				if len(e.calls) != 1 {
					t.Fatal("cancel/dispose retried")
				}
			})
		}
	}
}

func exchangeFacts(s bridge.Selection) bridge.SelectionFacts {
	known := func(v string) bridge.ControlFact {
		if v == "" {
			return bridge.ControlFact{}
		}
		return bridge.ControlFact{Value: v, Literal: "visible-" + v, Source: "public-control"}
	}
	return bridge.SelectionFacts{Model: known(s.ModelID), Effort: known(s.Effort), Mode: known(s.Mode), Connector: known(s.ConnectorID), ObservedAtMillis: 9}
}

func portFacts(s domainselection.Selection) domainselection.Facts {
	known := func(v string) domainselection.ControlFact {
		if v == "" {
			return domainselection.ControlFact{}
		}
		return domainselection.ControlFact{Value: v, Literal: "visible-" + v, Source: domainselection.FactPublicControl}
	}
	return domainselection.Facts{Model: known(s.ModelID), Effort: known(s.Effort), Mode: known(s.Mode), Connector: known(s.ConnectorID), ObservedAtMillis: 9}
}

// Real pure approval and adapter, injected exchange only: no boot/live approval.
func TestObservedAccountReachesIndependentApprovalAndExactSend(t *testing.T) {
	approved := domainapproval.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 10, ExpiresAtMillis: 60000}
	for _, variant := range []string{"matching", "changed", "omitted"} {
		t.Run(variant, func(t *testing.T) {
			a, e, clock := adapterFixture(t)
			scope := account.Scope{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session"}
			owner, err := approval.New(scope, &gate.Mutex{}, clock)
			if err != nil {
				t.Fatal(err)
			}
			grant, err := owner.Approve(context.Background(), "explicit-approval", 0, approved)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := bridge.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 10, ExpiresAtMillis: 60000}
			if variant == "changed" {
				snapshot.PrincipalKey = strings.Repeat("d", 64)
			}
			if variant == "omitted" {
				snapshot = bridge.AccountObservation{}
			}
			e.hook = func(ctx context.Context, command bridge.Command) (bridge.Reply, error) {
				if r, ok := command.(bridge.VerifySendCommand); ok {
					return bridge.VerifiedReply{Verification: bridge.Verification{Account: snapshot, Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: exchangeFacts(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, EvidenceID: "proof-operation"}}, nil
				}
				r, ok := command.(bridge.SendCommand)
				if !ok {
					t.Fatal("unexpected command")
				}
				if r.Verification.Account != snapshot {
					t.Fatal("account changed before Send")
				}
				return bridge.SentReply{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: "submitted"}, nil
			}
			proof, err := a.VerifySend(verifyFixture())
			if err != nil {
				t.Fatal(err)
			}
			inspected := false
			err = grant.WithCurrent(context.Background(), scope, "explicit-approval", proof.Account, func(v account.Approval) error {
				inspected = true
				if v.PrincipalKey != approved.PrincipalKey {
					t.Fatal("configured account became authority")
				}
				return nil
			})
			if variant != "matching" {
				if err == nil || inspected || len(e.calls) != 1 {
					t.Fatal("missing or changed account authorized")
				}
				return
			}
			if err != nil || !inspected {
				t.Fatal("mapped snapshot lost approval", err)
			}
			request := sendFixture()
			request.Verification = *proof
			if _, err := a.Send(request); err != nil {
				t.Fatal(err)
			}
			if len(e.calls) != 2 {
				t.Fatal("unexpected dispatch count")
			}
		})
	}
}

// pages keeps the route that each owner's browser was last asked to prepare.
type pages struct {
	client.Browser
	last browser.Binding
}

func (p *pages) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	reply, err := p.Browser.Prepare(r)
	if reply != nil {
		p.last = reply.Binding
	}
	return reply, err
}

var pagesOf = map[*lifecycle.Capability]*pages{}

func prepareOn(s *lifecycle.Capability, ctx context.Context, deadline uint64) (*browser.Binding, error) {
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

// A gone page is told as such by each call that waits for it; every other
// failure of the exchange stays an unsettled call.
func TestAGonePagePassesThroughEveryWait(t *testing.T) {
	for _, failure := range []error{client.ErrPageGone, errors.New("lost")} {
		a, e, _ := adapterFixture(t)
		e.hook = func(context.Context, bridge.Command) (bridge.Reply, error) { return nil, failure }
		var want error = Unsettled
		if failure == client.ErrPageGone {
			want = client.ErrPageGone
		}
		verify, send := verifyFixture(), sendFixture()
		prepare := client.PrepareRequest{Lease: leaseFixture(), DeadlineMillis: deadline, Target: conversation.Target{Required: verify.Required, Mode: conversation.OwnedSaved, ConversationID: "conversation", PreviousUserTurnID: "u", PreviousReplyID: "r", Selection: selectionFixture()}}
		for name, call := range map[string]func() error{
			"prepare":     func() error { _, err := a.Prepare(prepare); return err },
			"verify-send": func() error { _, err := a.VerifySend(verify); return err },
			"send":        func() error { _, err := a.Send(send); return err },
			"observe": func() error {
				_, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), Limit: 1, DeadlineMillis: send.DeadlineMillis})
				return err
			},
		} {
			before := len(e.calls)
			if err := call(); err != want || len(e.calls) != before+1 {
				t.Errorf("%s: %v, want %v", name, err, want)
			}
		}
	}
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capability.LiveConversation, resultID string) error {
	binding, _ := c.Admission()
	return c.AcknowledgeResult(ctx, binding, resultID)
}
