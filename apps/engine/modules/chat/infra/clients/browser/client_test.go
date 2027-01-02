package browser

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
)

// Strict CPU Exchange around the actual adapter/owner. It does not implement a
// pipe, browser, provider or durable repository, and never validates live routing.
type clockFixture struct {
	now uint64
}

func (c *clockFixture) NowMillis() uint64 { return c.now }

type exchangeFixture struct {
	calls    []browser.Command
	hook     func(context.Context, browser.Command) (browser.Reply, error)
	lostSend bool
}

func (e *exchangeFixture) Exchange(ctx context.Context, c browser.Command) (browser.Reply, error) {
	e.calls = append(e.calls, c)
	if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
		panic("deadline context missing")
	}
	if e.hook != nil {
		return e.hook(ctx, c)
	}
	return e.answer(c)
}

func (e *exchangeFixture) answer(c browser.Command) (browser.Reply, error) {
	switch r := c.(type) {
	case browser.PrepareCommand:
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
			Observed:           exchangeFacts(r.Requested),
			PreviousUserTurnID: r.PreviousUserTurnID,
			PreviousReplyID:    r.PreviousReplyID,
			IntentDigest:       r.IntentDigest,
			EvidenceID:         "proof-" + r.Binding.Reservation.Identity.OperationID,
		}}, nil
	case browser.SendCommand:
		if e.lostSend {
			return nil, errors.New("private exchange send diagnostic")
		}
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
			ObservedAtMillis: 11,
			UserTurnID:       "user-" + suffix,
			ReplyID:          "reply-" + suffix,
		}
		switch r.AfterSequence {
		case 0:
			event.Kind = "accepted"
			if r.Binding.Document.ProviderState == "home" {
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
			return browser.ObserveResponse{}, nil
		}
		return browser.ObserveResponse{Events: []browser.Observation{event}}, nil
	}
	panic("unexpected command variant")
}
func leaseFixture() turn.Reservation {
	return turn.Reservation{
		Identity: turn.Identity{
			ProfileID:   "profile",
			OwnerID:     "owner",
			SessionID:   "session",
			TaskID:      "task",
			TurnID:      "turn",
			OperationID: "operation",
			Generation:  9007199254740993,
		},
		BackendGeneration: "backend",
		Ordinal:           3,
		Generation:        9007199254740995,
	}
}
func bindingFixture() turn.Binding {
	return turn.Binding{
		Reservation: leaseFixture(),
		Document: turn.Document{
			ProviderState:      turn.ProviderBound,
			ViewID:             "view",
			ViewGeneration:     9007199254740997,
			DocumentGeneration: 9007199254740999,
			ConversationID:     "conversation",
		},
	}
}
func selectionFixture() selection.Selection {
	return selection.Selection{
		Provider:         "farol",
		Alias:            "chatgpt",
		AccountID:        "account",
		ModelID:          "cheap",
		Effort:           "low",
		Mode:             "standard",
		ToolsEnabled:     true,
		ConnectorID:      "connector",
		ConnectorGrantID: "grant",
	}
}
func adapterFixture(t *testing.T) (*Client, *exchangeFixture, *clockFixture) {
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

func verifyFixture() browser.VerifySendCommand {
	return browser.VerifySendCommand{
		Required: selection.RequiredControls{
			Model:     true,
			Effort:    true,
			Mode:      true,
			Connector: true,
		},
		Binding:            bindingFixture(),
		Requested:          selectionFixture(),
		PreviousUserTurnID: "previous-user",
		PreviousReplyID:    "previous-reply",
		IntentDigest:       digest,
		DeadlineMillis:     deadline,
	}
}
func sendFixture() browser.SendCommand {
	r := verifyFixture()
	return browser.SendCommand{
		Binding:        r.Binding,
		IntentDigest:   digest,
		Prompt:         "fixture\ninput",
		DeadlineMillis: deadline,
		Verification: browser.SendVerification{
			Binding:            r.Binding,
			Pinned:             r.Requested,
			Required:           r.Required,
			Observed:           portFacts(r.Requested),
			PreviousUserTurnID: r.PreviousUserTurnID,
			PreviousReplyID:    r.PreviousReplyID,
			IntentDigest:       digest,
			EvidenceID:         "proof-operation",
		},
	}
}
func TestFourIndependentValueMappingsPreserveExactGenerationAndIntent(t *testing.T) {
	a, e, _ := adapterFixture(t)
	chosen := selectionFixture()
	prepare := browser.PrepareCommand{
		Lease: leaseFixture(),
		Target: conversation.Target{
			Required: selection.RequiredControls{
				Model:     true,
				Effort:    true,
				Mode:      true,
				Connector: true,
			},
			Mode:               conversation.OwnedSaved,
			ConversationID:     "conversation",
			PreviousUserTurnID: "previous-user",
			PreviousReplyID:    "previous-reply",
			Selection:          chosen,
			Resolution: selection.ModelResolution{
				RequestedAlias:    "configured",
				RequestedExecutor: "farol",
				RequestedEffort:   "",
				RequestedMode:     "standard",
				Resolved:          chosen,
				ConfigSHA256:      digest,
				TranslationID:     "default-to-low",
			},
		},
		DeadlineMillis: deadline,
	}
	reply, err := a.Prepare(prepare)
	if err != nil || reply.Binding.Reservation != prepare.Lease || !reply.Saved {
		t.Fatalf("prepare=%+v %v", reply, err)
	}
	command := e.calls[0].(browser.PrepareCommand)
	if command.DeadlineMillis != deadline || command.Lease.Identity.Generation != 9007199254740993 || command.Lease.Generation != 9007199254740995 || command.Target.Resolution.RequestedEffort != "" || command.Target.Resolution.ConfigSHA256 != digest || command.Target.Resolution.Resolved.ModelID != "cheap" || command.Target.Selection.ConnectorGrantID != "grant" || command.Target.PreviousReplyID != "previous-reply" {
		t.Fatal("prepare values lost or coerced")
	}
	proof, err := a.VerifySend(verifyFixture())
	if err != nil || proof.Binding != bindingFixture() || proof.Observed != portFacts(chosen) {
		t.Fatalf("proof=%+v %v", proof, err)
	}
	sent, err := a.Send(sendFixture())
	if err != nil || sent.Status != clientport.Submitted || sent.VerificationID != proof.EvidenceID {
		t.Fatalf("send=%+v %v", sent, err)
	}
	s := e.calls[2].(browser.SendCommand)
	if s.Prompt != "fixture\ninput" || s.Verification.PreviousUserTurnID != "previous-user" || s.Binding.Document.DocumentGeneration != 9007199254740999 || s.IntentDigest != digest {
		t.Fatal("send mapping changed exact values")
	}
	observed, err := a.Observe(browser.ObserveCommand{
		Binding:        bindingFixture(),
		DeadlineMillis: deadline,
	})
	if err != nil || len(observed.Events) != 1 || observed.Events[0].Binding != bindingFixture() || observed.Events[0].Sequence != 1 {
		t.Fatalf("observe=%+v %v", observed, err)
	}
	o := e.calls[3].(browser.ObserveCommand)
	if o.Limit != browser.MaxObserveEvents || o.AfterSequence != 0 || o.DeadlineMillis != deadline {
		t.Fatal("observe bound/default mapping lost")
	}
	if len(e.calls) != 4 {
		t.Fatal("unexpected exchange calls")
	}
}
func TestInvalidInputRefusesBeforeExchange(t *testing.T) {
	cases := map[string]func(*Client) error{
		"profile": func(a *Client) error {
			r := browser.ObserveCommand{
				Binding:        bindingFixture(),
				DeadlineMillis: deadline,
			}
			r.Binding.Reservation.Identity.ProfileID = "other"
			_, err := a.Observe(r)
			return err
		},
		"backend": func(a *Client) error {
			r := browser.ObserveCommand{
				Binding:        bindingFixture(),
				DeadlineMillis: deadline,
			}
			r.Binding.Reservation.BackendGeneration = "other"
			_, err := a.Observe(r)
			return err
		},
		"ordinal": func(a *Client) error {
			r := browser.ObserveCommand{
				Binding:        bindingFixture(),
				DeadlineMillis: deadline,
			}
			r.Binding.Reservation.Ordinal = 6
			_, err := a.Observe(r)
			return err
		},
		"generation": func(a *Client) error {
			r := browser.ObserveCommand{
				Binding:        bindingFixture(),
				DeadlineMillis: deadline,
			}
			r.Binding.Document.DocumentGeneration = 0
			_, err := a.Observe(r)
			return err
		},
		"target": func(a *Client) error {
			_, err := a.Prepare(browser.PrepareCommand{
				Lease:          leaseFixture(),
				DeadlineMillis: deadline,
			})
			return err
		},
		"digest": func(a *Client) error {
			r := verifyFixture()
			r.IntentDigest = "raw"
			_, err := a.VerifySend(r)
			return err
		},
		"proof": func(a *Client) error {
			r := sendFixture()
			r.Verification.Binding.Document.ViewGeneration++
			_, err := a.Send(r)
			return err
		},
		"prompt-size": func(a *Client) error {
			r := sendFixture()
			r.Prompt = strings.Repeat("x", MaxPromptBytes+1)
			_, err := a.Send(r)
			return err
		},
		"prompt-utf8": func(a *Client) error {
			r := sendFixture()
			r.Prompt = string([]byte{255})
			_, err := a.Send(r)
			return err
		},
		"ids": func(a *Client) error {
			r := verifyFixture()
			r.PreviousReplyID = ""
			_, err := a.VerifySend(r)
			return err
		},
		"limit": func(a *Client) error {
			_, err := a.Observe(browser.ObserveCommand{
				Binding:        bindingFixture(),
				Limit:          129,
				DeadlineMillis: deadline,
			})
			return err
		},
		"sequence": func(a *Client) error {
			_, err := a.Observe(browser.ObserveCommand{
				Binding:        bindingFixture(),
				AfterSequence:  math.MaxUint64,
				DeadlineMillis: deadline,
			})
			return err
		},
		"expired":       func(a *Client) error { r := sendFixture(); r.DeadlineMillis = 10; _, err := a.Send(r); return err },
		"zero-deadline": func(a *Client) error { r := sendFixture(); r.DeadlineMillis = 0; _, err := a.Send(r); return err },
		"overflow-deadline": func(a *Client) error {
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

type journalFixture struct {
	revision uint64
	last     repoport.JournalEntry
}

func (*journalFixture) OpenJournal(_ context.Context, s journal.Scope) (*repoport.JournalHead, error) {
	return &repoport.JournalHead{
		Scope: s,
		Root:  chatRoot,
	}, nil
}
func (j *journalFixture) CommitJournal(_ context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	// A cancel may take the place of the pending entry written last.
	if replaces := w.Entry.Kind == "cancel" && w.Revision == j.revision; w.PreviousRevision != j.revision && !replaces {
		return nil, errors.New("fixture revision")
	}
	j.revision, j.last = w.Revision, w.Entry
	return &repoport.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*journalFixture) RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type resultFixture struct {
	mu    sync.Mutex
	calls int
}

func (r *resultFixture) RetainResult(_ context.Context, w repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return &repoport.RetainReceipt{
		Binding:      w.Binding,
		Result:       w.Result,
		Bytes:        len(w.Payload),
		Conversation: w.Conversation,
		Publication:  published(),
	}, nil
}

// No case here reads a result back or fences the store.
func (*resultFixture) ReadResult(context.Context, repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	panic("unused fixture capability")
}
func (*resultFixture) FenceResults(context.Context) error { panic("unused fixture capability") }

func serviceFixture(t *testing.T) (*lifecyclecap.Capability, *exchangeFixture, *resultFixture, conversation.Input) {
	t.Helper()
	a, e, _ := adapterFixture(t)
	retained := &resultFixture{}
	s, i := ownerOver(t, a, &journalFixture{}, retained)
	return s, e, retained, i
}

func ownerOver(t *testing.T, b clientport.Browser, written *journalFixture, retained *resultFixture) (*lifecyclecap.Capability, conversation.Input) {
	t.Helper()
	routes := &pages{Browser: b}
	s, err := lifecyclecap.New(context.Background(), journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          written,
		Browser:          routes,
		Results:          retained,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[s] = routes
	i := conversation.Input{
		Required: selection.RequiredControls{
			Model:     true,
			Effort:    true,
			Mode:      true,
			Connector: true,
		},
		Binding: turn.TurnBinding{
			ProfileID:         "profile",
			BackendGeneration: "backend",
			OwnerID:           "owner",
			SessionID:         "session",
			TaskID:            "task",
			TaskEpoch:         17,
			ParticipantID:     "participant",
			TurnID:            "turn-1",
			OperationID:       "operation-1",
			TurnGeneration:    1,
		},
		Selection: selectionFixture(),
		Prompt:    "fixture input",
	}
	return s, i
}

// lateBrowser is the actual adapter with a clock that passes the deadline once a
// verification was accepted.
type lateBrowser struct {
	*Client
	verified func()
}

func (b lateBrowser) VerifySend(r browser.VerifySendCommand) (*browser.SendVerification, error) {
	proof, err := b.Client.VerifySend(r)
	b.verified()
	return proof, err
}

func TestConstructorRefusesMissingOrEndedComposition(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var typedExchange *exchangeFixture
	var typedClock *clockFixture
	cases := []struct {
		ctx      context.Context
		scope    Scope
		exchange clientport.Exchange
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
func exchangeFacts(s selection.Selection) selection.Facts {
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

func portFacts(s selection.Selection) selection.Facts {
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

// A gone page is told as such by each call that waits for it; every other
// failure of the exchange stays an unsettled call.
func TestAGonePagePassesThroughEveryWait(t *testing.T) {
	for _, failure := range []error{clientport.ErrPageGone, errors.New("lost")} {
		a, e, _ := adapterFixture(t)
		e.hook = func(context.Context, browser.Command) (browser.Reply, error) { return nil, failure }
		var want error = Unsettled
		if failure == clientport.ErrPageGone {
			want = clientport.ErrPageGone
		}
		verify, send := verifyFixture(), sendFixture()
		prepare := browser.PrepareCommand{
			Lease:          leaseFixture(),
			DeadlineMillis: deadline,
			Target: conversation.Target{
				Required:           verify.Required,
				Mode:               conversation.OwnedSaved,
				ConversationID:     "conversation",
				PreviousUserTurnID: "u",
				PreviousReplyID:    "r",
				Selection:          selectionFixture(),
			},
		}
		for name, call := range map[string]func() error{
			"prepare":     func() error { _, err := a.Prepare(prepare); return err },
			"verify-send": func() error { _, err := a.VerifySend(verify); return err },
			"send":        func() error { _, err := a.Send(send); return err },
			"observe": func() error {
				_, err := a.Observe(browser.ObserveCommand{
					Binding:        bindingFixture(),
					Limit:          1,
					DeadlineMillis: send.DeadlineMillis,
				})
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
func acknowledgeOn(ctx context.Context, c capabilityport.LiveConversation, resultID string) error {
	return c.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  *c.Admission(),
		ResultID: resultID,
	})
}
