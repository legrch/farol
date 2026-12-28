package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/selection"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Controlled composition: the actual Chat lifecycle, browser adapter, result
// store, model resolver, account owner and model policy run; journal publication
// and the physical browser boundary are scripted. This is not native storage,
// DOM, installed-provider or delivery acceptance.

// newIngress composes the ingress as boot does, but over a fixed account clock.
func newIngress(service *chatlifecycle.Service, peer wire.Context, owner string) (*Ingress, error) {
	parts := turnsvc.Dependencies{
		Conversations: chatlifecycle.NewConversations(service),
		ProfileID:     peer.ProfileId, BackendGeneration: peer.BackendGeneration, OwnerID: owner,
		Resolver: selection.Resolver{Digests: intent.SHA256{}},
		Owners:   approval.Owners{Gate: func() domainowner.Gate { return gate.New() }},
		Consent:  consent.New(model.Browser{}),
		Clock:    &accountClock{now: 1}, NewID: envelope.NewID, Gate: gate.New(),
	}
	turns, err := turnsvc.New(parts)
	if err != nil {
		return nil, err
	}
	return New(Config{Facade: conversation.New(service), Peer: peer, Owner: owner, Turns: turns})
}

type accountClock struct{ now uint64 }

func (c *accountClock) NowMillis() uint64 { return c.now }

type chatJournal struct {
	revision uint64
	entries  []repo.JournalEntry
	fail     string
	after    func(string)
}

func (j *chatJournal) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s}, nil
}

func (j *chatJournal) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	// The cancel of a preparation that was not handed out takes its place.
	undoes := w.Entry.Kind == "cancel" && w.Revision == j.revision && j.entries[len(j.entries)-1].Effect == "prepare"
	if w.PreviousRevision != j.revision && !undoes {
		return nil, errors.New("controlled revision conflict")
	}
	j.revision = w.Revision
	j.entries = append(j.entries, w.Entry)
	if j.after != nil {
		j.after(w.Entry.Kind)
	}
	if w.Entry.Kind == j.fail {
		return nil, errors.New("controlled publication ACK lost")
	}
	return &repo.JournalReceipt{Write: w}, nil
}

type chatClock struct{}

func (chatClock) NowMillis() uint64 { return 1 }

type chatPhysical struct {
	account       bridge.AccountObservation
	sends         int
	observes      int
	prepares      int
	distinctViews bool
	// unsent: no desktop is given a command.
	unsent bool
}

func (p *chatPhysical) Exchange(_ context.Context, c bridge.Command) (bridge.Reply, error) {
	if p.unsent {
		return nil, client.ErrNotHandedOut
	}
	switch r := c.(type) {
	case bridge.PrepareCommand:
		p.prepares++
		view := "view"
		if p.distinctViews {
			view = fmt.Sprintf("view-%d", r.Lease.SlotOrdinal)
		}
		state, cid := "home", ""
		if r.Target.Mode == "owned-saved" {
			state, cid = "bound", r.Target.ConversationID
		}
		return bridge.PreparedReply{Readiness: "ready", Saved: state == "bound", Binding: bridge.Binding{ProviderState: state, Lease: r.Lease, ViewID: view, ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationID: cid}}, nil
	case bridge.VerifySendCommand:
		fact := func(value string) bridge.ControlFact {
			return bridge.ControlFact{Value: value, Literal: value, Source: "public-control"}
		}
		connector := bridge.ControlFact{Source: "unknown"}
		if r.Requested.ToolsEnabled {
			connector = fact(r.Requested.ConnectorID)
		}
		return bridge.VerifiedReply{Verification: bridge.Verification{Account: p.account, Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: bridge.SelectionFacts{Model: fact(r.Requested.ModelID), Effort: fact(r.Requested.Effort), Mode: fact(r.Requested.Mode), Connector: connector, ObservedAtMillis: 1}, IntentDigest: r.IntentDigest, EvidenceID: "proof-" + r.Binding.Lease.Identity.OperationID, PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID}}, nil
	case bridge.SendCommand:
		p.sends++
		return bridge.SentReply{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: "submitted"}, nil
	case bridge.ObserveCommand:
		p.observes++
		e := bridge.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, ObservedAtMillis: 1, UserTurnID: "user-" + r.Binding.Lease.Identity.TurnID, ReplyID: "reply-" + r.Binding.Lease.Identity.TurnID}
		switch r.AfterSequence {
		case 0:
			e.Kind = "accepted"
			if r.Binding.ProviderState == "home" {
				e.ProviderConversationID = "conversation-" + r.Binding.Lease.Identity.TaskID
			}
		case 1:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "first", "Useful before tool. "
		case 2:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "after", "Continued after read."
		case 3:
			e.Kind = "completed"
		case 4:
			e.Kind = "quiescent"
		default:
			return bridge.ObservedReply{}, nil
		}
		return bridge.ObservedReply{Events: []bridge.Observation{e}}, nil
	default:
		return nil, errors.New("unexpected controlled browser command")
	}
}

type chatFixture struct {
	ingress  *Ingress
	journal  *chatJournal
	physical *chatPhysical
}

func newChatFixture(t *testing.T) *chatFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	scope := journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	physical := &chatPhysical{}
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, physical, chatClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := result.NewMemory(ctx, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatJournal{}
	service, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := newIngress(service, wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	return &chatFixture{ingress: ingress, journal: journal, physical: physical}
}

func chatInput(tools bool) wire.ChatCreate {
	selection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "controlled-account", ModelId: "controlled-model", Effort: "low", Mode: "standard", ToolsEnabled: tools}
	if tools {
		selection.ConnectorId = "connector"
		selection.ConnectorGrantId = "grant"
	}
	return wire.ChatCreate{Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true, Connector: tools}, SessionId: "session", Prompt: "Controlled useful conversation", Selection: selection, Resolution: wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", ConfigSHA256: strings.Repeat("a", 64), TranslationId: "configured", Resolved: selection}}
}

func (f *chatFixture) retained() int { return FixtureOf(f.ingress).Retained() }

// published is a turn that the contract admits beside the ingress.
func published(b conversation.Binding) conversation.Input {
	w := chatInput(false)
	r := resolution(w.Resolution)
	return conversation.Input{Binding: b, Required: conversation.RequiredControls{Model: true, Effort: true, Mode: true}, Selection: conversation.Selection(chosen(w.Selection)), Resolution: conversation.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: conversation.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}, Prompt: w.Prompt}
}

// stepDeadline is what the sender of queued turns gives one of its steps.
func stepDeadline() uint64 { return uint64(time.Now().Add(10 * time.Second).UnixMilli()) }
