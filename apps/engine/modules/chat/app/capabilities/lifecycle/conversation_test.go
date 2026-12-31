package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
)

// CPU fixtures around the real lifecycle service. No browser, filesystem journal,
// provider account, connector, host operation or client compatibility is claimed.
type conversationBrowser struct {
	verifyHook func(*domainbrowser.SendVerification)
	browserFixture
	prepares                    []client.PrepareRequest
	verifies                    []domainbrowser.VerifySendRequest
	sent                        []client.SendRequest
	events                      []domainbrowser.Observation
	verifyFault, sendReplyFault string
	observeFault                string
	prepareOther                bool
	// ownerRequired: the page of a preparation waits for its owner.
	ownerRequired bool
	// gone names the one wait that the end of the desktop's pipe cuts.
	gone string
	// unsent names the one command that no desktop is given.
	unsent      string
	observeHook func(domainbrowser.ObserveRequest)
}

func (b *conversationBrowser) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	b.prepares = append(b.prepares, r)
	if b.unsent == "prepare" {
		return nil, client.ErrNotHandedOut
	}
	if b.gone == "prepare" {
		return nil, client.ErrPageGone
	}
	cid := "fixture-conversation"
	if r.Lease.Identity.TaskID != "task-1" {
		cid += "-" + r.Lease.Identity.TaskID
	}
	if r.Target.Mode == conversation.OwnedSaved {
		cid = r.Target.ConversationID
	}
	if b.prepareOther {
		cid = "other-conversation"
	}
	state, saved := domainbrowser.ProviderHome, false
	if r.Target.Mode == conversation.NewSaved {
		cid = ""
	} else {
		state, saved = domainbrowser.ProviderBound, true
	}
	readiness := client.Ready
	if b.ownerRequired {
		readiness = client.OwnerRequired
	}
	return &client.PrepareResponse{Saved: saved, Readiness: readiness, Binding: domainbrowser.Binding{ProviderState: state, Lease: r.Lease, ViewID: fmt.Sprintf("view-%d", r.Lease.SlotOrdinal), ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationID: cid}}, nil
}
func (b *conversationBrowser) VerifySend(r domainbrowser.VerifySendRequest) (*domainbrowser.SendVerification, error) {
	b.verifies = append(b.verifies, r)
	if b.unsent == "verify-send" {
		return nil, client.ErrNotHandedOut
	}
	if b.gone == "verify-send" {
		return nil, client.ErrPageGone
	}
	v := &domainbrowser.SendVerification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: fixtureFacts(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, EvidenceID: fmt.Sprintf("verify-%d", len(b.verifies))}
	switch b.verifyFault {
	case "account":
		v.Pinned.AccountID = "other"
	case "model":
		v.Observed.Model.Value = "other"
	case "effort":
		v.Observed.Effort.Value = "high"
	case "connector":
		v.Observed.Connector.Value = "other"
	case "mode":
		v.Observed.Mode.Value = "pro"
	case "grant":
		v.Pinned.ConnectorGrantID = "other"
	case "digest":
		v.IntentDigest = strings.Repeat("f", 64)
	case "view":
		v.Binding.ViewGeneration++
	case "document":
		v.Binding.DocumentGeneration++
	case "lease":
		v.Binding.Lease.SlotGeneration++
	case "user":
		v.PreviousUserTurnID = "other"
	case "reply":
		v.PreviousReplyID = "other"
	case "reuse":
		v.EvidenceID = "verify-1"
	case "nil":
		return nil, nil
	case "error":
		return nil, errors.New("private verification diagnostic")
	}
	if b.verifyHook != nil {
		b.verifyHook(v)
	}
	return v, nil
}
func (b *conversationBrowser) Send(r client.SendRequest) (*client.SendResponse, error) {
	b.sent = append(b.sent, r)
	if b.unsent == "send" {
		return nil, client.ErrNotHandedOut
	}
	if b.gone == "send" {
		return nil, client.ErrPageGone
	}
	reply := &client.SendResponse{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: client.Submitted}
	switch b.sendReplyFault {
	case "nil":
		return nil, nil
	case "error":
		return nil, errors.New("private send diagnostic")
	case "witness":
		reply.VerificationID = "other"
	case "not-sent":
		reply.Status = client.NotSent
	}
	return reply, nil
}
func (b *conversationBrowser) Observe(r domainbrowser.ObserveRequest) (*domainbrowser.ObserveResponse, error) {
	if b.unsent == "observe" {
		return nil, client.ErrNotHandedOut
	}
	if b.observeHook != nil {
		b.observeHook(r)
	}
	if b.gone == "observe" {
		return nil, client.ErrPageGone
	}
	if r.AfterSequence >= uint64(len(b.events)) {
		return &domainbrowser.ObserveResponse{}, nil
	}
	event := b.events[r.AfterSequence]
	event.Binding = r.Binding
	if event.Kind == domainbrowser.Accepted && r.Binding.ProviderState == domainbrowser.ProviderHome {
		event.ProviderConversationID = "fixture-conversation"
		if r.Binding.Lease.Identity.TaskID != "task-1" {
			event.ProviderConversationID += "-" + r.Binding.Lease.Identity.TaskID
		}
	}
	event.Sequence = r.AfterSequence + 1
	switch b.observeFault {
	case "binding":
		event.Binding.DocumentGeneration++
	case "sequence":
		event.Sequence++
	case "user":
		event.UserTurnID = "other"
	case "size":
		event.ReplyID = strings.Repeat("x", 121)
	case "error":
		return nil, errors.New("private observe diagnostic")
	case "gap":
		return &domainbrowser.ObserveResponse{Gap: true}, nil
	}
	return &domainbrowser.ObserveResponse{Events: []domainbrowser.Observation{event}}, nil
}
func selected() selection.Selection {
	return selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "fixture-account", ModelID: "fixture-cheap", Effort: "low", ToolsEnabled: true, ConnectorID: "fixture-connector", ConnectorGrantID: "fixture-grant"}
}
func conversationOwner(t *testing.T) (*Capability, *conversationBrowser, *journalFixture, *resultFixture) {
	t.Helper()
	b, j, r := &conversationBrowser{}, &journalFixture{}, &resultFixture{}
	s, err := New(context.Background(), journal.Scope{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend"}, Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: r, ResultBytesLimit: OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	return s, b, j, r
}
func input(n string) conversation.Input {
	return conversation.Input{Required: selection.RequiredControls{Model: true, Effort: true, Connector: true}, Binding: route(n), Selection: selected(), Prompt: "fixture prompt " + n}
}
func createPrepared(t *testing.T, s *Capability) (*liveConversation, *domainbrowser.Binding) {
	t.Helper()
	c, err := createOn(s, context.Background(), input("1"))
	if err != nil {
		t.Fatal(err)
	}
	binding, err := prepareOn(s, context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	return c, binding
}
func observations(user, reply, text string) []domainbrowser.Observation {
	return []domainbrowser.Observation{{Kind: domainbrowser.Accepted, UserTurnID: user}, {Kind: domainbrowser.AnswerDelta, UserTurnID: user, ReplyID: reply, SegmentID: "segment-" + reply, Text: text}, {Kind: domainbrowser.Completed, UserTurnID: user, ReplyID: reply}, {Kind: domainbrowser.Quiescent, UserTurnID: user, ReplyID: reply}}
}
func observeOK(t *testing.T, c *liveConversation) {
	t.Helper()
	if err := c.Observe(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
}
func followInput() conversation.Input {
	i := input("1")
	i.Binding.TurnID = "turn-2"
	i.Binding.OperationID = "operation-2"
	i.Binding.TurnGeneration++
	i.Prompt = "Return the fixture nonce."
	return i
}
func completedFirst(t *testing.T, s *Capability, b *conversationBrowser) (*liveConversation, conversation.Input) {
	t.Helper()
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	r, err := c.Result(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.acknowledge(context.Background(), r.ResultID); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	return c, followInput()
}

func TestVerificationMismatchNeverCallsSend(t *testing.T) {
	for _, fault := range []string{"account", "model", "effort", "connector", "mode", "grant", "digest", "view", "document", "lease", "user", "reply", "nil", "error"} {
		t.Run(fault, func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.verifyFault = fault
			if err := c.Send(context.Background(), 100); err != domainlifecycle.Unsettled {
				t.Fatalf("send=%v", err)
			}
			if len(b.sent) != 0 || len(b.verifies) != 1 {
				t.Fatal("verification failure sent")
			}
			if err := c.Send(context.Background(), 100); err != domainlifecycle.Unsettled {
				t.Fatal("unknown verification retried")
			}
			if len(b.verifies) != 1 || len(b.sent) != 0 {
				t.Fatal("retried effect")
			}
		})
	}
}
func TestLostSendReplyIsStickyAndNeverResends(t *testing.T) {
	for _, fault := range []string{"nil", "error", "witness", "not-sent"} {
		t.Run(fault, func(t *testing.T) {
			s, b, _, r := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.sendReplyFault = fault
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			result, err := c.Result(context.Background())
			if err != nil || result.Complete {
				t.Fatalf("result=%+v %v", result, err)
			}
			if fault == "not-sent" {
				if result.Outcome != string(turn.Failed) || r.calls != 1 {
					t.Fatal("known failure not retained")
				}
			} else if result.Outcome != string(turn.UnknownOutcome) {
				t.Fatal("lost reply became known")
			}
			if err := c.Send(context.Background(), 100); err == nil {
				t.Fatal("second Send accepted")
			}
			frames, err := c.Events(context.Background(), 0)
			if err != nil || len(frames) != 1 || !strings.Contains(string(frames[0].Data), "response.failed") {
				t.Fatalf("terminal=%+v %v", frames, err)
			}
			if len(b.sent) != 1 || len(b.verifies) != 1 {
				t.Fatal("lost reply resent")
			}
		})
	}
}

func TestSemanticRedrawEqualBlocksAndChangedCommittedBlock(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "same")
	first := b.events[1]
	other := first
	other.SegmentID = "second"
	changed := first
	changed.Text = "changed"
	b.events = []domainbrowser.Observation{b.events[0], first, first, other, changed}
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	frames, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	deltas := 0
	for _, frame := range frames {
		if strings.Contains(string(frame.Data), "response.output_text.delta") {
			deltas++
		}
	}
	if deltas != 2 || c.handle.output.Text() != "samesame" {
		t.Fatal("text identity dedup lost repeated paragraph")
	}
	if err := c.Observe(context.Background(), 100); err != domainlifecycle.Unsettled {
		t.Fatal("mutated committed output published")
	}
	if len(b.sent) != 1 {
		t.Fatal("mutation resent")
	}
}
func TestFrameACKDoesNotAcknowledgeResultAndReplayIsExact(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	frames, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		if _, err := c.AcknowledgeFrame(context.Background(), f.Sequence); err != nil {
			t.Fatal(err)
		}
	}
	result, err := c.Result(context.Background())
	if err != nil || result.Acknowledged {
		t.Fatal("frame ACK released business delivery")
	}
	replay, err := c.Events(context.Background(), 3)
	if err != nil || len(replay) != len(frames)-3 || string(replay[0].Data) != string(frames[3].Data) {
		t.Fatal("reconnect order changed")
	}
	if _, err := followOn(s, context.Background(), c, followInput()); err != domainlifecycle.Unsettled {
		t.Fatal("socket delivery released")
	}
}

func TestFrozenOwnerCanSettleButRetirementRefusesActiveObservation(t *testing.T) {
	b, j := &conversationBrowser{}, &retirementJournal{}
	s, err := New(context.Background(), journal.Scope{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend"}, Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: &resultFixture{}, ResultBytesLimit: OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	if err := c.acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	b.observeHook = func(domainbrowser.ObserveRequest) {
		if _, err := retired(s, context.Background()); err != domainlifecycle.Busy {
			t.Fatalf("retirement during Observe=%v", err)
		}
	}
	observeOK(t, c)
	if _, err := retired(s, context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestBackpressureIsBoundedAndFrameACKAllowsContiguousReconnect(t *testing.T) {
	for _, ack := range []bool{false, true} {
		t.Run(fmt.Sprint(ack), func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			c.handle.frames, _ = stream.New(stream.ScopeOf(c.handle.fixed), stream.Limits{Frames: 4, FrameBytes: 1024, Bytes: 4096})
			block := domainbrowser.Observation{Kind: domainbrowser.AnswerDelta, UserTurnID: "user-1", ReplyID: "reply-1", SegmentID: "block", Text: "one"}
			second := block
			second.SegmentID = "second"
			second.Text = "two"
			b.events = []domainbrowser.Observation{{Kind: domainbrowser.Accepted, UserTurnID: "user-1"}, block, second}
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			observeOK(t, c)
			observeOK(t, c)
			if ack {
				frames, err := c.Events(context.Background(), 0)
				if err != nil {
					t.Fatal(err)
				}
				for _, frame := range frames {
					if _, err := c.AcknowledgeFrame(context.Background(), frame.Sequence); err != nil {
						t.Fatal(err)
					}
				}
			}
			writes := j.count()
			err := c.Observe(context.Background(), 100)
			if !ack {
				if err != domainlifecycle.Unsettled || j.count() != writes || c.handle.output.Text() != "one" {
					t.Fatal("overflow published partial state")
				}
				return
			}
			if err != nil || c.handle.output.Text() != "onetwo" {
				t.Fatalf("drained result=%v", err)
			}
			if _, err := c.Events(context.Background(), 0); err != stream.Gap {
				t.Fatal("eviction hid reconnect gap")
			}
			frames, err := c.Events(context.Background(), 4)
			if err != nil || len(frames) != 1 || frames[0].Sequence != 5 {
				t.Fatal("contiguous reconnect changed")
			}
			if len(b.sent) != 1 {
				t.Fatal("backpressure resent")
			}
		})
	}
}
func TestPrivateBytesAndSelectionConflictBeforeEffects(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	i := input("1")
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	for _, changed := range []conversation.Input{
		{Required: i.Required, Binding: i.Binding, Selection: i.Selection, Prompt: "different"},
		{Required: selection.RequiredControls{Model: true, Effort: true}, Binding: i.Binding, Selection: selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "other", ModelID: "fixture-cheap", Effort: "low"}, Prompt: i.Prompt},
	} {
		if _, err := createOn(s, ctx, changed); err != turn.Conflict {
			t.Fatalf("conflict=%v", err)
		}
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := sendOn(s, ctx, c.handle, "changed prompt", 100, i.Binding.OperationID); err != domainlifecycle.Mismatch {
		t.Fatalf("changed Send=%v", err)
	}
	if len(b.sent) != 0 || len(b.verifies) != 0 {
		t.Fatal("intent conflict made effects")
	}
}

func TestInvocationSelectionEvidenceRemainsImmutableWhileQueued(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	i := input("1")
	original := i.Selection
	i.Resolution = selection.ModelResolution{RequestedAlias: "configured-cheap", RequestedExecutor: "farol", RequestedEffort: "", Resolved: original, ConfigSHA256: strings.Repeat("a", 64), TranslationID: "fixture-default-to-low"}
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	check := func(e selection.Evidence) {
		if e.Requested != original || e.Resolution.Resolved != original || e.Resolution.RequestedEffort != "" || e.ResolutionSource != "configured" {
			t.Fatalf("immutable evidence=%+v", e)
		}
	}
	if err := c.WithConversation(ctx, func(state conversation.State) error {
		check(state.Evidence)
		if state.Evidence.AdmissionSource != "unknown" || state.Evidence.ObservationSource != "unknown" || state.Evidence.Observed != (selection.Facts{}).Projection() {
			t.Fatal("ready echoed input as admission/observation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	i.Selection.ModelID = "edited-model"
	i.Resolution.Resolved = i.Selection
	i.Resolution.ConfigSHA256 = strings.Repeat("b", 64)
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if b.verifies[0].Requested != original {
		t.Fatal("queued selection silently re-resolved")
	}
	if err := c.WithConversation(ctx, func(state conversation.State) error {
		check(state.Evidence)
		if state.Evidence.AdmissionSource != "chat-policy" || state.Evidence.ObservationSource != "field-facts" || state.Evidence.Observed != fixtureFacts(original).Projection() {
			t.Fatal("selection proof strength missing")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := createOn(s, ctx, i); err != turn.Conflict {
		t.Fatal("historical selection rewritten")
	}
}
func TestMissingResolutionProofAndInvalidTranslationAreExplicit(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	i := input("1")
	ctx := context.Background()
	wrong := i
	wrong.Resolution = selection.ModelResolution{RequestedAlias: "alias", RequestedExecutor: "farol", Resolved: i.Selection, ConfigSHA256: strings.Repeat("a", 64), TranslationID: "fixture"}
	wrong.Resolution.Resolved.ModelID = "different"
	if _, err := createOn(s, ctx, wrong); err != domainlifecycle.Invalid {
		t.Fatalf("crossed resolution=%v", err)
	}
	if len(b.prepares) != 0 || len(b.sent) != 0 {
		t.Fatal("invalid resolution made effects")
	}
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WithConversation(ctx, func(state conversation.State) error {
		if state.Evidence.ResolutionSource != "unknown" || state.Evidence.Resolution != (selection.ModelResolution{}) {
			t.Fatal("missing proof invented")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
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

// Pure lifecycle fixtures only: no native, filesystem, provider or transport
// evidence. Literal oracle sizes intentionally do not use production limits.
type conversationByteCorpus struct{ name, prefix, unit string }

func conversationByteCorpora() []conversationByteCorpus {
	return []conversationByteCorpus{
		{"ASCII", "Ready: ", "a"},
		{"Cyrillic", "Ответ: ", "я"},
		{"emoji", "Ready 😀: ", "😀"},
		{"escaped_control", "Ready:\n", "\x00"},
	}
}

func conversationByteText(t *testing.T, corpus conversationByteCorpus, size int) string {
	t.Helper()
	remaining := size - len(corpus.prefix)
	// Put ASCII padding before the repeated unit so a multibyte overflow ends
	// in a whole Cyrillic/emoji rune, rather than merely an ASCII extra byte.
	text := corpus.prefix + strings.Repeat("x", remaining%len(corpus.unit)) + strings.Repeat(corpus.unit, remaining/len(corpus.unit))
	if len(text) != size || !utf8.ValidString(text) {
		t.Fatalf("invalid byte oracle: size=%d got=%d UTF-8=%v", size, len(text), utf8.ValidString(text))
	}
	return text
}

// The adapter initially knows only Accepted plus the useful prefix. The rest of
// the answer is appended by the test only after actual public delta delivery.
func conversationBytePrefix(t *testing.T, s *Capability, browser *conversationBrowser, retained *resultFixture, prefix string) (*liveConversation, []stream.Frame, *int) {
	t.Helper()
	ctx := context.Background()
	c, _ := createPrepared(t, s)
	observed := new(int)
	browser.observeHook = func(r domainbrowser.ObserveRequest) {
		*observed++
		if r.Limit != 1 || r.AfterSequence != uint64(*observed-1) {
			t.Fatalf("unexpected observation request: %+v", r)
		}
	}
	browser.events = []domainbrowser.Observation{
		{Kind: domainbrowser.Accepted, UserTurnID: "byte-user"},
		{Kind: domainbrowser.AnswerDelta, UserTurnID: "byte-user", ReplyID: "byte-reply", SegmentID: "prefix", Text: prefix},
	}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	frames, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 4 || conversationByteDeltas(t, frames) != prefix {
		t.Fatal("useful prefix was not delivered through output_text.delta")
	}
	for _, frame := range frames {
		if frame.Kind == stream.Terminal {
			t.Fatal("prefix delivery published a terminal")
		}
	}
	if result, err := c.Result(ctx); result != nil || !errors.Is(err, domainlifecycle.Unsettled) || retained.calls != 0 || len(retained.payload) != 0 {
		t.Fatalf("prefix became retained success: result=%+v err=%v retains=%d", result, err, retained.calls)
	}
	if err := c.WithConversation(ctx, func(state conversation.State) error {
		if state.HasResult || state.DeliveryAcknowledged || state.LifecycleSettled || state.FollowReady || state.Released {
			t.Fatalf("prefix became settled: %+v", state)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return c, frames, observed
}

func conversationByteDeltas(t *testing.T, frames []stream.Frame) string {
	t.Helper()
	var text strings.Builder
	for _, frame := range frames {
		var body struct{ Type, Delta string }
		if err := json.Unmarshal(frame.Data, &body); err != nil {
			t.Fatal(err)
		}
		if body.Type == "response.output_text.delta" {
			if frame.Kind != stream.Delta {
				t.Fatal("output_text.delta has incorrect frame kind")
			}
			text.WriteString(body.Delta)
		}
	}
	return text.String()
}

func conversationByteAppend(browser *conversationBrowser, remainder string) {
	browser.events = append(browser.events,
		domainbrowser.Observation{Kind: domainbrowser.AnswerDelta, UserTurnID: "byte-user", ReplyID: "byte-reply", SegmentID: "remainder", Text: remainder},
		domainbrowser.Observation{Kind: domainbrowser.Completed, UserTurnID: "byte-user", ReplyID: "byte-reply"},
		domainbrowser.Observation{Kind: domainbrowser.Quiescent, UserTurnID: "byte-user", ReplyID: "byte-reply"},
	)
}

func TestConversationOutputByteBoundaries(t *testing.T) {
	for _, corpus := range conversationByteCorpora() {
		for _, size := range []int{8191, 8192, 8193} {
			t.Run(fmt.Sprintf("%s/%d", corpus.name, size), func(t *testing.T) {
				s, browser, journal, retained := conversationOwner(t)
				text := conversationByteText(t, corpus, size)
				c, early, observed := conversationBytePrefix(t, s, browser, retained, corpus.prefix)
				conversationByteAppend(browser, text[len(corpus.prefix):])
				if size == 8193 {
					conversationByteOverflow(t, s, c, browser, journal, retained, corpus.prefix, early, observed)
					return
				}
				ctx := context.Background()
				observeOK(t, c)
				frames, err := c.Events(ctx, 0)
				if err != nil || conversationByteDeltas(t, frames) != text {
					t.Fatalf("incremental output changed bytes: err=%v", err)
				}
				if result, err := c.Result(ctx); result != nil || !errors.Is(err, domainlifecycle.Unsettled) || retained.calls != 0 {
					t.Fatal("full text without Completed became success")
				}
				var captured store.RetainRequest
				retained.hook = func(r store.RetainRequest) { captured = r }
				observeOK(t, c)
				result, err := c.Result(ctx)
				if err != nil || result == nil || !result.Complete || result.Outcome != string(turn.Completed) || result.Code != "PROVIDER_COMPLETED" || result.Acknowledged || len(result.Text) != size || result.Text != text {
					t.Fatalf("terminal result changed bytes/outcome: size=%d result=%+v err=%v", size, result, err)
				}
				if retained.calls != 1 || len(retained.payload) != size || !bytes.Equal(retained.payload, []byte(text)) || !bytes.Equal(captured.Payload, []byte(text)) || captured.Result.Outcome != turn.Completed || captured.Result.ID != result.ResultID || !captured.Conversation.Complete || !captured.Conversation.Valid(captured.Result, captured.Payload) {
					t.Fatal("retained terminal does not preserve the exact output bytes")
				}
				frames, err = c.Events(ctx, 0)
				if err != nil || len(frames) != 9 || conversationByteDeltas(t, frames) != text {
					t.Fatalf("completed stream: frames=%d err=%v", len(frames), err)
				}
				var terminal struct {
					Type     string
					Response struct {
						Status string
						Output []struct{ Content []struct{ Type, Text string } }
					}
				}
				last := frames[len(frames)-1]
				if err := json.Unmarshal(last.Data, &terminal); err != nil {
					t.Fatal(err)
				}
				if last.Kind != stream.Terminal || terminal.Type != "response.completed" || terminal.Response.Status != "completed" || len(terminal.Response.Output) != 1 || len(terminal.Response.Output[0].Content) != 1 || terminal.Response.Output[0].Content[0].Type != "output_text" || terminal.Response.Output[0].Content[0].Text != text {
					t.Fatal("completed event lost exact text")
				}
				if corpus.name == "escaped_control" && len(last.Data) <= size {
					t.Fatal("control fixture did not exercise encoded frame expansion")
				}
				if len(browser.sent) != 1 || *observed != 4 {
					t.Fatalf("completion performed extra adapter work: sends=%d observations=%d", len(browser.sent), *observed)
				}
			})
		}
	}
}

func conversationByteOverflow(t *testing.T, s *Capability, c *liveConversation, browser *conversationBrowser, journal *journalFixture, retained *resultFixture, prefix string, early []stream.Frame, observed *int) {
	t.Helper()
	ctx := context.Background()
	writes := journal.count()
	before, err := s.queue.Snapshot(c.handle.fixed.Identity())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Observe(ctx, 100); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow did not fence observation: %v", err)
	}
	if result, err := c.Result(ctx); result != nil || !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow exposed truncated success: result=%+v err=%v", result, err)
	}
	if frames, err := c.Events(ctx, 0); frames != nil || !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow exposed a stream after owner fencing: frames=%d err=%v", len(frames), err)
	}
	called := false
	if err := c.WithConversation(ctx, func(conversation.State) error { called = true; return nil }); !errors.Is(err, domainlifecycle.Unsettled) || called {
		t.Fatal("overflow granted a settled conversation projection")
	}
	if err := c.handle.WithCurrent(ctx, func(current *capability.CurrentTurn) error {
		if current == nil || current.Persistence != capability.UnknownCommit || current.Turn.HasResult || current.Turn.DeliveryAcknowledged || current.Turn.LifecycleSettled {
			t.Fatalf("overflow misrepresented unknown persistence: %+v", current)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if next, err := followOn(s, ctx, c, followInput()); next != nil || !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow granted Follow: conversation=%p err=%v", next, err)
	}
	if err := c.acknowledge(ctx, c.handle.fixed.OperationID); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow granted result ACK: %v", err)
	}
	if ack, err := c.AcknowledgeFrame(ctx, early[len(early)-1].Sequence); ack != "" || !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow granted frame ACK: ack=%s err=%v", ack, err)
	}
	if err := c.Observe(ctx, 100); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow granted observation retry: %v", err)
	}
	if _, err := c.handle.transition(ctx, awaitOwner(before.Binding)); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow granted an owner wait: %v", err)
	}
	if err := c.Send(ctx, 100); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow granted replacement Send: %v", err)
	}
	if binding, err := prepareOn(s, ctx, 100); binding != nil || !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatalf("overflow granted Prepare: binding=%+v err=%v", binding, err)
	}
	for _, in := range []conversation.Input{input("1"), input("2")} {
		if next, err := createOn(s, ctx, in); next != nil || !errors.Is(err, domainlifecycle.Unsettled) {
			t.Fatalf("overflow granted replay/replacement admission: conversation=%p err=%v", next, err)
		}
	}
	// Public methods truthfully refuse reads after fencing. Inspect only the
	// already committed candidate to exclude hidden terminal/truncated publication.
	after, err := s.queue.Snapshot(c.handle.fixed.Identity())
	stored, frameErr := c.handle.frames.After(stream.ScopeOf(c.handle.fixed), 0)
	if err != nil || frameErr != nil || before != after || !reflect.DeepEqual(stored, early) || c.handle.frames.Snapshot().Terminal || c.handle.output.Text() != prefix || c.handle.output.Complete || c.handle.sourceSequence != 2 || c.handle.releasedRevision != 0 || !s.unknown {
		t.Fatalf("overflow changed committed state: snapshot=%v frames=%v", err, frameErr)
	}
	if journal.count() != writes || retained.calls != 0 || len(retained.payload) != 0 || len(browser.prepares) != 1 || len(browser.verifies) != 1 || len(browser.sent) != 1 || *observed != 3 {
		t.Fatalf("overflow/retry performed effects: writes=%d/%d retains=%d prepares=%d verifies=%d sends=%d observations=%d", journal.count(), writes, retained.calls, len(browser.prepares), len(browser.verifies), len(browser.sent), *observed)
	}
}

func TestConversationEscapedFrameByteBudget(t *testing.T) {
	s, browser, journal, retained := conversationOwner(t)
	corpus := conversationByteCorpora()[3]
	text := conversationByteText(t, corpus, 8192)
	c, early, observed := conversationBytePrefix(t, s, browser, retained, corpus.prefix)
	// A bounded white-box budget injects a narrower delivery frame capacity;
	// raw output still fits 8192 bytes, but each NUL encodes as six JSON bytes.
	buffer, err := stream.New(stream.ScopeOf(c.handle.fixed), stream.Limits{Frames: 128, FrameBytes: 8192, Bytes: 65536})
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range early {
		if _, err := buffer.Append(frame.Kind, frame.Data); err != nil {
			t.Fatal(err)
		}
	}
	c.handle.frames = buffer
	encoded, err := json.Marshal(text[len(corpus.prefix):])
	if err != nil || len(encoded) <= 8192 {
		t.Fatalf("fixture did not exceed encoded frame budget: bytes=%d err=%v", len(encoded), err)
	}
	conversationByteAppend(browser, text[len(corpus.prefix):])
	conversationByteOverflow(t, s, c, browser, journal, retained, corpus.prefix, early, observed)
}

func ownerReadProbe(t *testing.T, c *liveConversation) []byte {
	t.Helper()
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	view, _ := s.queue.Snapshot(h.fixed.Identity())
	probe := map[string]any{"revision": s.revision, "fence": s.fence, "unknown": s.unknown, "frozen": s.frozen, "retiring": s.retiring, "pending": s.pending != nil, "retired": s.retired != nil, "view": view, "fixed": h.fixed, "registered": s.handles[h.fixed.OperationID] == h, "closed": h.closed, "observing": h.observing, "prompt": h.prompt, "sourceSequence": h.sourceSequence, "released": h.releasedRevision, "ack": h.ackRevision, "settled": h.settledRevision, "output": h.output, "frames": h.frames.Snapshot(), "provider": c.providerID, "verification": h.verification}
	encoded, err := json.Marshal(probe)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}
func assertOwnerReadUnchanged(t *testing.T, c *liveConversation, before []byte) {
	t.Helper()
	if !bytes.Equal(before, ownerReadProbe(t, c)) {
		t.Fatal("read mutated owner state")
	}
}

// queueView is what the queue holds of the turn of c.
func queueView(t *testing.T, s *Capability, c *liveConversation) turn.Snapshot {
	t.Helper()
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	view, err := s.queue.Snapshot(c.handle.fixed.Identity())
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestAConversationWithoutAHandleOwnsNoAdmission(t *testing.T) {
	var none *liveConversation
	for _, absent := range []*liveConversation{none, {}} {
		if binding, ok := absent.Admission(); ok || binding != (turn.TurnBinding{}) {
			t.Fatal("forged owner")
		}
	}
}
