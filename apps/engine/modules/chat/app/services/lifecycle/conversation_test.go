package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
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
	return &client.PrepareResponse{Saved: saved, Readiness: client.Ready, Binding: domainbrowser.Binding{ProviderState: state, Lease: r.Lease, ViewID: fmt.Sprintf("view-%d", r.Lease.SlotOrdinal), ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationID: cid}}, nil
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
func conversationOwner(t *testing.T) (*Service, *conversationBrowser, *journalFixture, *resultFixture) {
	t.Helper()
	b, j, r := &conversationBrowser{}, &journalFixture{}, &resultFixture{}
	s, err := New(context.Background(), journal.Scope{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend"}, Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: r, ResultBytesLimit: OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	return s, b, j, r
}
func input(n string) capability.ConversationInput {
	return capability.ConversationInput{Required: selection.RequiredControls{Model: true, Effort: true, Connector: true}, Binding: route(n), Selection: selected(), Prompt: "fixture prompt " + n}
}
func createPrepared(t *testing.T, s *Service) (*Conversation, *domainbrowser.Binding) {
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
func observeOK(t *testing.T, c *Conversation) {
	t.Helper()
	if err := c.Observe(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
}
func followInput() capability.ConversationInput {
	i := input("1")
	i.Binding.TurnID = "turn-2"
	i.Binding.OperationID = "operation-2"
	i.Binding.TurnGeneration++
	i.Prompt = "Return the fixture nonce."
	return i
}
func completedFirst(t *testing.T, s *Service, b *conversationBrowser) (*Conversation, capability.ConversationInput) {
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
	if err := c.Acknowledge(context.Background(), r.ResultID); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	return c, followInput()
}
func TestConversationCanonicalFollowupAndIncrementalResult(t *testing.T) {
	bytes, err := os.ReadFile("../../../inbound/peers/conversation/testdata/followup.json")
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Selection    selection.Selection `json:"selection"`
		Conversation string              `json:"provider_conversation"`
		Turns        []struct {
			Operation, Turn, Prompt string
			User                    string `json:"user_turn"`
			Reply                   string
			Segments                []struct{ ID, Text string }
		}
	}
	if err := json.Unmarshal(bytes, &vector); err != nil {
		t.Fatal(err)
	}
	s, b, j, retained := conversationOwner(t)
	ctx := context.Background()
	first := input("1")
	first.Selection = vector.Selection
	first.Prompt = vector.Turns[0].Prompt
	c, err := createOn(s, ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := prepareOn(s, ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	b.events = observations(vector.Turns[0].User, vector.Turns[0].Reply, vector.Turns[0].Segments[0].Text)
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	if _, err := c.Result(ctx); err != Unsettled {
		t.Fatalf("early result=%v", err)
	}
	early, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(early) != 4 || !strings.Contains(string(early[3].Data), "response.output_text.delta") || strings.Contains(string(early[3].Data), "response.completed") {
		t.Fatalf("incremental frames=%+v", early)
	}
	if _, err := followOn(s, ctx, c, followInput()); err != Unsettled {
		t.Fatalf("unsettled follow=%v", err)
	}
	observeOK(t, c)
	result, err := c.Result(ctx)
	if err != nil || !result.Complete || result.Text != "pear" || result.Acknowledged || result.Observed != fixtureFacts(vector.Selection).Projection() {
		t.Fatalf("result=%+v %v", result, err)
	}
	for n := 0; n < 2; n++ {
		if _, err := c.Result(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Events(ctx, 0); err != nil {
			t.Fatal(err)
		}
	}
	replay, err := createOn(s, ctx, first)
	if err != nil || replay != c {
		t.Fatalf("replay=%p %v", replay, err)
	}
	if len(b.sent) != 1 {
		t.Fatal("reads redispatched")
	}
	if _, err := followOn(s, ctx, c, followInput()); err != Unsettled {
		t.Fatal("result read released slot")
	}
	if err := c.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	if _, err := followOn(s, ctx, c, followInput()); err != Unsettled {
		t.Fatal("ACK without quiescence released")
	}
	observeOK(t, c)
	second := followInput()
	second.Prompt = vector.Turns[1].Prompt
	next, err := followOn(s, ctx, c, second)
	if err != nil {
		t.Fatal(err)
	}
	nextBinding, err := prepareOn(s, ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if nextBinding.ConversationID != vector.Conversation || binding.ConversationID != "" || binding.ProviderState != domainbrowser.ProviderHome || nextBinding.ProviderState != domainbrowser.ProviderBound || nextBinding.Lease.SlotOrdinal != binding.Lease.SlotOrdinal || nextBinding.Lease.SlotGeneration != binding.Lease.SlotGeneration+1 {
		t.Fatalf("follow binding=%+v", nextBinding)
	}
	b.events = observations(vector.Turns[1].User, vector.Turns[1].Reply, vector.Turns[1].Segments[0].Text)
	if err := next.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, next)
	observeOK(t, next)
	observeOK(t, next)
	nextResult, err := next.Result(ctx)
	if err != nil || !nextResult.Complete || nextResult.Text != "pear" {
		t.Fatalf("next=%+v %v", nextResult, err)
	}
	if len(b.sent) != 2 || len(b.verifies) != 2 || b.sent[0].Verification.EvidenceID == b.sent[1].Verification.EvidenceID || b.verifies[1].PreviousUserTurnID != vector.Turns[0].User || b.verifies[1].PreviousReplyID != vector.Turns[0].Reply || b.verifies[1].Binding != *nextBinding {
		t.Fatal("fresh exact followup verification missing")
	}
	encoded, _ := json.Marshal(j.writes)
	if strings.Contains(string(encoded), "pear") || strings.Contains(string(encoded), "fixture prompt") {
		t.Fatal("journal disclosed private content")
	}
	if retained.calls != 2 || string(retained.payload) != "pear" {
		t.Fatal("actual known retention missing")
	}
}
func TestVerificationMismatchNeverCallsSend(t *testing.T) {
	for _, fault := range []string{"account", "model", "effort", "connector", "mode", "grant", "digest", "view", "document", "lease", "user", "reply", "nil", "error"} {
		t.Run(fault, func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.verifyFault = fault
			if err := c.Send(context.Background(), 100); err != Unsettled {
				t.Fatalf("send=%v", err)
			}
			if len(b.sent) != 0 || len(b.verifies) != 1 {
				t.Fatal("verification failure sent")
			}
			if err := c.Send(context.Background(), 100); err != Unsettled {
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
func TestFollowBindingChangesRefuseBeforeSecondSend(t *testing.T) {
	for _, fault := range []string{"conversation", "reuse", "model", "user"} {
		t.Run(fault, func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			c, in := completedFirst(t, s, b)
			next, err := followOn(s, context.Background(), c, in)
			if err != nil {
				t.Fatal(err)
			}
			if fault == "conversation" {
				b.prepareOther = true
			}
			_, err = prepareOn(s, context.Background(), 100)
			if fault == "conversation" {
				if err != Unsettled {
					t.Fatal("wrong conversation prepared")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b.verifyFault = fault
			if err := next.Send(context.Background(), 100); err != Unsettled {
				t.Fatal("invalid follow witness accepted")
			}
			if len(b.sent) != 1 {
				t.Fatal("follow failure sent")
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
	if err := c.Observe(context.Background(), 100); err != Unsettled {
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
	if _, err := followOn(s, context.Background(), c, followInput()); err != Unsettled {
		t.Fatal("socket delivery released")
	}
}

func TestConversationSixthWaitsWithoutCreatingSixthView(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	var first *Conversation
	for n := 1; n <= 6; n++ {
		c, err := createOn(s, ctx, input(fmt.Sprint(n)))
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			first = c
		}
	}
	for n := 1; n <= 5; n++ {
		binding, err := prepareOn(s, ctx, 100)
		if err != nil || binding.Lease.SlotOrdinal != uint8(n) {
			t.Fatalf("slot %d: %+v %v", n, binding, err)
		}
	}
	if _, err := prepareOn(s, ctx, 100); err != turn.Capacity || len(b.prepares) != 5 {
		t.Fatalf("sixth prepared: %v", err)
	}
	b.events = observations("user-1", "reply-1", "pear")
	if err := first.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, first)
	observeOK(t, first)
	observeOK(t, first)
	observeOK(t, first)
	if _, err := prepareOn(s, ctx, 100); err != turn.Capacity {
		t.Fatal("quiescence without ACK reused")
	}
	if err := first.Acknowledge(ctx, first.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	binding, err := prepareOn(s, ctx, 100)
	if err != nil || len(b.prepares) != 6 || binding.Lease.Identity.TaskID != "task-6" || binding.Lease.SlotOrdinal != 1 || binding.Lease.SlotGeneration != 2 {
		t.Fatalf("sixth=%+v %v", binding, err)
	}
}
func TestConversationCannotForkOldSettledTurn(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	first, in := completedFirst(t, s, b)
	if _, err := followOn(s, context.Background(), first, in); err != nil {
		t.Fatal(err)
	}
	fork := in
	fork.Binding.OperationID = "fork-operation"
	fork.Binding.TurnID = "fork-turn"
	fork.Binding.TurnGeneration++
	if _, err := followOn(s, context.Background(), first, fork); err != turn.Conflict {
		t.Fatalf("old turn forked: %v", err)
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
	if err := c.Acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	b.observeHook = func(domainbrowser.ObserveRequest) {
		if _, err := retired(s, context.Background()); err != Busy {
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
			c.handle.frames, _ = stream.New(streamScope(c.handle.fixed), stream.Limits{Frames: 4, FrameBytes: 1024, Bytes: 4096})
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
				if err != Unsettled || j.count() != writes || c.handle.output.Text() != "one" {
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
	for _, changed := range []capability.ConversationInput{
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
	if _, err := sendOn(s, ctx, c.handle, "changed prompt", 100, i.Binding.OperationID); err != Mismatch {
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
	if err := c.WithConversation(ctx, func(state capability.ConversationState) error {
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
	if err := c.WithConversation(ctx, func(state capability.ConversationState) error {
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
	if _, err := createOn(s, ctx, wrong); err != Invalid {
		t.Fatalf("crossed resolution=%v", err)
	}
	if len(b.prepares) != 0 || len(b.sent) != 0 {
		t.Fatal("invalid resolution made effects")
	}
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WithConversation(ctx, func(state capability.ConversationState) error {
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

func TestConversationPromptByteBoundaries(t *testing.T) {
	for _, corpus := range conversationByteCorpora() {
		for _, size := range []int{8191, 8192, 8193} {
			t.Run(fmt.Sprintf("%s/%d", corpus.name, size), func(t *testing.T) {
				s, browser, journal, retained := conversationOwner(t)
				ctx := context.Background()
				in := input("1")
				in.Prompt = conversationByteText(t, corpus, size)
				writes := journal.count()
				c, err := createOn(s, ctx, in)
				if size == 8193 {
					if c != nil || !errors.Is(err, Invalid) {
						t.Fatalf("oversized prompt admitted: conversation=%p err=%v", c, err)
					}
					if journal.count() != writes || len(browser.prepares) != 0 || len(browser.verifies) != 0 || len(browser.sent) != 0 || retained.calls != 0 {
						t.Fatal("prompt refusal occurred after journal/browser/retention effects")
					}
					// A valid subsequent admission proves refusal did not fence the owner.
					if next, err := createOn(s, ctx, input("1")); err != nil || next == nil {
						t.Fatalf("refused prompt poisoned admission: conversation=%p err=%v", next, err)
					}
					return
				}
				if err != nil || c == nil {
					t.Fatalf("valid prompt refused: conversation=%p err=%v", c, err)
				}
				if _, err := prepareOn(s, ctx, 100); err != nil {
					t.Fatal(err)
				}
				if err := c.Send(ctx, 100); err != nil {
					t.Fatal(err)
				}
				if len(browser.sent) != 1 || len(browser.verifies) != 1 || len(browser.prepares) != 1 {
					t.Fatalf("adapter calls: prepare=%d verify=%d send=%d", len(browser.prepares), len(browser.verifies), len(browser.sent))
				}
				if got := browser.sent[0].Prompt; len(got) != size || !bytes.Equal([]byte(got), []byte(in.Prompt)) {
					t.Fatalf("Send changed prompt bytes: want=%d got=%d", size, len(got))
				}
				if retained.calls != 0 {
					t.Fatal("Send invented an output result")
				}
			})
		}
	}
}

// The adapter initially knows only Accepted plus the useful prefix. The rest of
// the answer is appended by the test only after actual public delta delivery.
func conversationBytePrefix(t *testing.T, s *Service, browser *conversationBrowser, retained *resultFixture, prefix string) (*Conversation, []stream.Frame, *int) {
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
	if result, err := c.Result(ctx); result != nil || !errors.Is(err, Unsettled) || retained.calls != 0 || len(retained.payload) != 0 {
		t.Fatalf("prefix became retained success: result=%+v err=%v retains=%d", result, err, retained.calls)
	}
	if err := c.WithConversation(ctx, func(state capability.ConversationState) error {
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
				if result, err := c.Result(ctx); result != nil || !errors.Is(err, Unsettled) || retained.calls != 0 {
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

func conversationByteOverflow(t *testing.T, s *Service, c *Conversation, browser *conversationBrowser, journal *journalFixture, retained *resultFixture, prefix string, early []stream.Frame, observed *int) {
	t.Helper()
	ctx := context.Background()
	writes := journal.count()
	before, err := s.queue.Snapshot(identity(c.handle.fixed))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Observe(ctx, 100); !errors.Is(err, Unsettled) {
		t.Fatalf("overflow did not fence observation: %v", err)
	}
	if result, err := c.Result(ctx); result != nil || !errors.Is(err, Unsettled) {
		t.Fatalf("overflow exposed truncated success: result=%+v err=%v", result, err)
	}
	if frames, err := c.Events(ctx, 0); frames != nil || !errors.Is(err, Unsettled) {
		t.Fatalf("overflow exposed a stream after owner fencing: frames=%d err=%v", len(frames), err)
	}
	called := false
	if err := c.WithConversation(ctx, func(capability.ConversationState) error { called = true; return nil }); !errors.Is(err, Unsettled) || called {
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
	if next, err := followOn(s, ctx, c, followInput()); next != nil || !errors.Is(err, Unsettled) {
		t.Fatalf("overflow granted Follow: conversation=%p err=%v", next, err)
	}
	if err := c.Acknowledge(ctx, c.handle.fixed.OperationID); !errors.Is(err, Unsettled) {
		t.Fatalf("overflow granted result ACK: %v", err)
	}
	if ack, err := c.AcknowledgeFrame(ctx, early[len(early)-1].Sequence); ack != "" || !errors.Is(err, Unsettled) {
		t.Fatalf("overflow granted frame ACK: ack=%s err=%v", ack, err)
	}
	if err := c.Observe(ctx, 100); !errors.Is(err, Unsettled) {
		t.Fatalf("overflow granted observation retry: %v", err)
	}
	if _, err := applyOn(s, ctx, c.handle, Change{Action: Resume, Binding: before.Binding}); !errors.Is(err, Unsettled) {
		t.Fatalf("overflow granted Resume: %v", err)
	}
	if err := c.Send(ctx, 100); !errors.Is(err, Unsettled) {
		t.Fatalf("overflow granted replacement Send: %v", err)
	}
	if binding, err := prepareOn(s, ctx, 100); binding != nil || !errors.Is(err, Unsettled) {
		t.Fatalf("overflow granted Prepare: binding=%+v err=%v", binding, err)
	}
	for _, in := range []capability.ConversationInput{input("1"), input("2")} {
		if next, err := createOn(s, ctx, in); next != nil || !errors.Is(err, Unsettled) {
			t.Fatalf("overflow granted replay/replacement admission: conversation=%p err=%v", next, err)
		}
	}
	// Public methods truthfully refuse reads after fencing. Inspect only the
	// already committed candidate to exclude hidden terminal/truncated publication.
	after, err := s.queue.Snapshot(identity(c.handle.fixed))
	stored, frameErr := c.handle.frames.After(streamScope(c.handle.fixed), 0)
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
	buffer, err := stream.New(streamScope(c.handle.fixed), stream.Limits{Frames: 128, FrameBytes: 8192, Bytes: 65536})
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

// These CPU fixtures use the real owner/gate/queue and existing injected doubles.
// They do not prove native, filesystem, browser, provider or package behavior.
func assertFollowState(t *testing.T, c *Conversation, want [5]bool) capability.ConversationState {
	t.Helper()
	b := c.owner.deps.Browser.(*conversationBrowser)
	j := c.owner.deps.Journal.(*journalFixture)
	r := c.owner.deps.Results.(*resultFixture)
	before := ownerReadProbe(t, c)
	writes, prepares, verifies, sends, retains := j.count(), len(b.prepares), len(b.verifies), len(b.sent), r.calls
	var state capability.ConversationState
	if err := c.WithConversation(context.Background(), func(s capability.ConversationState) error {
		state = s
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := [5]bool{state.HasResult, state.DeliveryAcknowledged, state.LifecycleSettled, state.Released, state.FollowReady}
	if got != want || state.Unsent || state.Binding != c.handle.fixed || state.Requested != c.handle.target.Selection {
		t.Fatalf("state=%+v flags=%v want=%v", state, got, want)
	}
	assertOwnerReadUnchanged(t, c, before)
	if j.count() != writes || len(b.prepares) != prepares || len(b.verifies) != verifies || len(b.sent) != sends || r.calls != retains {
		t.Fatal("state read invoked an effect port")
	}
	return state
}

func followCompleted(t *testing.T) (*Service, *Conversation, *conversationBrowser, *journalFixture, *resultFixture) {
	t.Helper()
	s, b, j, r := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		observeOK(t, c)
	}
	return s, c, b, j, r
}

func TestFollowStateRequiresAcknowledgementSettlementAndCommittedRelease(t *testing.T) {
	for _, ackFirst := range []bool{true, false} {
		name := "settlement-first"
		if ackFirst {
			name = "ack-first"
		}
		t.Run(name, func(t *testing.T) {
			s, c, _, j, retained := followCompleted(t)
			ctx := context.Background()
			result, err := c.Result(ctx)
			if err != nil || !result.Complete || result.Text != "pear" {
				t.Fatal("actual completed result missing", result, err)
			}
			assertFollowState(t, c, [5]bool{true, false, false, false, false})
			view := queueView(t, s, c)
			ack := Change{Action: Acknowledge, ResultID: result.ResultID}
			settle := Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: view.Binding, ResultID: result.ResultID, Sequence: view.LastSequence + 1, Confirmed: true}}
			first, second := ack, settle
			want := [5]bool{true, true, false, false, false}
			if !ackFirst {
				first, second = settle, ack
				want = [5]bool{true, false, true, false, false}
			}
			if _, err := applyOn(s, ctx, c.handle, first); err != nil {
				t.Fatal(err)
			}
			assertFollowState(t, c, want)
			if _, err := followOn(s, ctx, c, followInput()); err != Unsettled {
				t.Fatal("one prerequisite permitted Follow", err)
			}
			if _, err := applyOn(s, ctx, c.handle, second); err != nil {
				t.Fatal(err)
			}
			// Apply commits each owning transition separately, so both witnesses
			// can be observed before the original release is committed.
			assertFollowState(t, c, [5]bool{true, true, true, false, false})
			if _, err := followOn(s, ctx, c, followInput()); err != Unsettled {
				t.Fatal("unreleased turn permitted Follow", err)
			}
			before, err := c.Result(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := applyOn(s, ctx, c.handle, Change{Action: Release, Reservation: view.Reservation}); err != nil {
				t.Fatal(err)
			}
			state := assertFollowState(t, c, [5]bool{true, true, true, true, true})
			if state.Prepared || j.writes[len(j.writes)-1].Entry.Kind != "release" || c.handle.releasedRevision != j.writes[len(j.writes)-1].Revision {
				t.Fatal("release was inferred from retained queue binding")
			}
			after, err := c.Result(ctx)
			if err != nil || *after != *before || retained.calls != 1 || string(retained.payload) != "pear" {
				t.Fatal("projection changed retained result", after, err)
			}
		})
	}
}

func TestFollowStateRunningReadsAreObservationOnly(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	c, err := createOn(s, ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	state := assertFollowState(t, c, [5]bool{})
	if state.Prepared {
		t.Fatal("queued turn advertised preparation")
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if !assertFollowState(t, c, [5]bool{}).Prepared {
		t.Fatal("existing prepared state lost")
	}
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal("observation changed explicit Send behavior", err)
	}
	assertFollowState(t, c, [5]bool{})
	observeOK(t, c)
	assertFollowState(t, c, [5]bool{})
	observeOK(t, c)
	assertFollowState(t, c, [5]bool{})
	observeOK(t, c)
	assertFollowState(t, c, [5]bool{true, false, false, false, false})
	if len(b.sent) != 1 {
		t.Fatal("state reads sent again")
	}
}

func TestFollowStateAutomaticReleaseInBothOrders(t *testing.T) {
	for _, ackFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "ack-first", false: "settlement-first"}[ackFirst], func(t *testing.T) {
			_, c, _, _, _ := followCompleted(t)
			ack := func() {
				if err := c.Acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			if ackFirst {
				ack()
				assertFollowState(t, c, [5]bool{true, true, false, false, false})
				observeOK(t, c)
			} else {
				observeOK(t, c)
				assertFollowState(t, c, [5]bool{true, false, true, false, false})
				ack()
			}
			assertFollowState(t, c, [5]bool{true, true, true, true, true})
		})
	}
}

func TestFollowStateOldHandleRetainsResultAndExactSuccessorReplay(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx := context.Background()
	first, in := completedFirst(t, s, b)
	assertFollowState(t, first, [5]bool{true, true, true, true, true})
	released := first.handle.releasedRevision
	before, err := first.Result(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next, err := followOn(s, ctx, first, in)
	if err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, first, [5]bool{true, true, true, true, false})
	assertFollowState(t, next, [5]bool{})
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	b.events = observations("user-2", "reply-2", "next answer")
	if err := next.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 4; n++ {
		observeOK(t, next)
	}
	if err := next.Acknowledge(ctx, in.Binding.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, next, [5]bool{true, true, true, true, true})
	thirdInput := in
	thirdInput.Binding.OperationID, thirdInput.Binding.TurnID = "operation-3", "turn-3"
	thirdInput.Binding.TurnGeneration++
	if _, err := followOn(s, ctx, next, thirdInput); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, next, [5]bool{true, true, true, true, false})
	assertFollowState(t, first, [5]bool{true, true, true, true, false})
	writes, sends := j.count(), len(b.sent)
	replay, err := followOn(s, ctx, first, in)
	if err != nil || replay != next {
		t.Fatal("exact known successor replay changed", replay, err)
	}
	changed := in
	changed.Prompt += " changed"
	if _, err := followOn(s, ctx, first, changed); err != turn.Conflict {
		t.Fatal("changed intent replay accepted", err)
	}
	if _, err := followOn(s, ctx, first, thirdInput); err != turn.Conflict {
		t.Fatal("old handle permitted a fork", err)
	}
	after, err := first.Result(ctx)
	if err != nil || *after != *before || first.handle.releasedRevision != released || j.count() != writes || len(b.sent) != sends {
		t.Fatal("old handle observation/replay changed result or released again", after, err)
	}
}

func TestFollowStateUnknownReleaseIsUnavailable(t *testing.T) {
	for _, fault := range []string{"nil", "error", "revision"} {
		t.Run(fault, func(t *testing.T) {
			_, c, b, j, _ := followCompleted(t)
			observeOK(t, c)
			assertFollowState(t, c, [5]bool{true, false, true, false, false})
			j.hook = func(w repo.JournalWrite) {
				if w.Entry.Kind == "release" {
					called := false
					if err := c.WithConversation(context.Background(), func(capability.ConversationState) error { called = true; return nil }); err != Busy || called {
						t.Fatal("pending release published state", err)
					}
					j.fault = fault
				}
			}
			if err := c.Acknowledge(context.Background(), c.handle.fixed.OperationID); err != Unsettled {
				t.Fatal("unknown release became known", err)
			}
			if c.handle.releasedRevision != 0 {
				t.Fatal("unknown release published original revision")
			}
			before, writes, sends := ownerReadProbe(t, c), j.count(), len(b.sent)
			called := false
			if err := c.WithConversation(context.Background(), func(capability.ConversationState) error { called = true; return nil }); err != Unsettled || called {
				t.Fatal("unknown owner published state", err)
			}
			assertOwnerReadUnchanged(t, c, before)
			if j.count() != writes || len(b.sent) != sends {
				t.Fatal("unknown release read retried")
			}
		})
	}
}

func TestFollowStateRequiresActualOutputCompletion(t *testing.T) {
	s, c, _, _, _ := followCompleted(t)
	// A domain result and all lifecycle receipts cannot substitute for the
	// actual semantic output completion owned by this same handle.
	s.deps.Gate.Lock()
	c.handle.output.Complete = false
	s.deps.Gate.Unlock()
	observeOK(t, c)
	if err := c.Acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, false})
	if _, err := followOn(s, context.Background(), c, followInput()); err != Unsettled {
		t.Fatal("domain completion substituted for actual output", err)
	}
}

func TestFollowStateToolCallAndUnknownOutcomeNeverReady(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("fixture-user", "fixture-reply", "useful before tool; ")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	binding := queueView(t, s, c).Binding
	applyOK(t, s, c.handle, Change{Action: RequestComputer, Binding: binding, CallID: "fixture-call"})
	assertFollowState(t, c, [5]bool{})
	if _, err := followOn(s, context.Background(), c, followInput()); err != Unsettled {
		t.Fatal("outstanding tool call permitted Follow", err)
	}
	applyOK(t, s, c.handle, Change{Action: ResolveComputer, Binding: binding, CallID: "fixture-call"})
	assertFollowState(t, c, [5]bool{})
	observeOK(t, c)
	observeOK(t, c)
	if err := c.Acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, true})
	// Exercise the independent owning unresolved guard even if the queue has
	// no outstanding call. This injected inconsistency must never advertise Follow.
	s.deps.Gate.Lock()
	c.handle.unresolvedCallID = "unresolved-return"
	s.deps.Gate.Unlock()
	assertFollowState(t, c, [5]bool{true, true, true, true, false})
	if _, err := followOn(s, context.Background(), c, followInput()); err != Unsettled {
		t.Fatal("unresolved owning tool return permitted Follow", err)
	}
	unknownOwner, b, _, _ := conversationOwner(t)
	unknown, _ := createPrepared(t, unknownOwner)
	b.sendReplyFault = "nil"
	if err := unknown.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, unknown, [5]bool{true, false, false, false, false})
	if err := unknown.Acknowledge(context.Background(), unknown.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, unknown, [5]bool{true, true, false, false, false})
	if _, err := followOn(unknownOwner, context.Background(), unknown, followInput()); err != Unsettled {
		t.Fatal("unknown outcome permitted Follow", err)
	}
}

func TestFollowStateReleasedRefusalIsNotCompleted(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	b.events[2].Kind = domainbrowser.Refused
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 4; n++ {
		observeOK(t, c)
	}
	if err := c.Acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, false})
	if _, err := followOn(s, context.Background(), c, followInput()); err != Unsettled {
		t.Fatal("released refusal permitted Follow", err)
	}
}

func TestFollowStateObservingAndFrozenOwner(t *testing.T) {
	s, c, b, _, _ := followCompleted(t)
	b.observeHook = func(domainbrowser.ObserveRequest) {
		called := false
		if err := c.WithConversation(context.Background(), func(capability.ConversationState) error { called = true; return nil }); err != Busy || called {
			t.Fatal("observing handle published state", err)
		}
	}
	observeOK(t, c)
	if err := c.Acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, true})
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, false})
	if _, err := followOn(s, context.Background(), c, followInput()); err != Frozen {
		t.Fatal("frozen owner permitted Follow", err)
	}
	sentinel := errors.New("inspect failure")
	if err := c.WithConversation(context.Background(), func(capability.ConversationState) error { return sentinel }); err != sentinel {
		t.Fatal("inspection failure changed", err)
	}
}

// An admitted turn whose queueing write is refused stays the caller's: the
// conversation comes back together with the error.
func TestConversationRefusedQueueingKeepsTheAdmittedTurn(t *testing.T) {
	refuseEnqueue := func(j *journalFixture) {
		j.hook = func(w repo.JournalWrite) {
			if w.Entry.Kind == string(Enqueue) {
				j.fault = "error"
			}
		}
	}
	t.Run("first", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		refuseEnqueue(j)
		c, err := createOn(s, context.Background(), input("1"))
		if c == nil || !errors.Is(err, Unsettled) || len(b.prepares) != 0 || len(b.sent) != 0 {
			t.Fatal(c, err, len(b.prepares), len(b.sent))
		}
		// The lost write fences the owner: a replay stays unknown, not softened.
		// This pins the earlier fence; the refused queueing itself is tested below.
		writes := j.count()
		if again, err := createOn(s, context.Background(), input("1")); again != nil || err != Unsettled || j.count() != writes {
			t.Fatal("lost queueing became known on replay", again, err)
		}
	})
	t.Run("followup", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		previous, next := completedFirst(t, s, b)
		prepares, sent := len(b.prepares), len(b.sent)
		refuseEnqueue(j)
		c, err := followOn(s, context.Background(), previous, next)
		if c == nil || !errors.Is(err, Unsettled) || len(b.prepares) != prepares || len(b.sent) != sent {
			t.Fatal(c, err, len(b.prepares), len(b.sent))
		}
		writes := j.count()
		if again, err := followOn(s, context.Background(), previous, next); again != nil || err != Unsettled || j.count() != writes {
			t.Fatal("lost queueing became known on replay", again, err)
		}
	})
}

// A full queue leaves the turn admitted and unqueued. Nothing will start it, so
// its exact replay answers like the first call until an explicit queueing does.
func TestConversationReplayKeepsTheRefusedQueueing(t *testing.T) {
	for _, kind := range []string{"first", "followup", "authorized"} {
		t.Run(kind, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			create := func() (*Conversation, error) { return createOn(s, ctx, input("1")) }
			if kind == "authorized" {
				guard := sendAuthorizationFunc(func(context.Context, capability.SendCurrent) error { return Unavailable })
				create = func() (*Conversation, error) { return createAuthorized(s, ctx, input("1"), guard) }
			}
			if kind == "followup" {
				previous, next := completedFirst(t, s, b)
				create = func() (*Conversation, error) { return followOn(s, ctx, previous, next) }
			}
			queued := make([]*Conversation, turn.MaxPending)
			for n := range queued {
				c, err := createOn(s, ctx, input(fmt.Sprintf("queued-%d", n)))
				if err != nil {
					t.Fatal(n, err)
				}
				queued[n] = c
			}
			c, err := create()
			if c == nil || err != turn.Capacity {
				t.Fatal("full queue accepted the turn", c, err)
			}
			refused := func() {
				t.Helper()
				writes, prepares, sent := j.count(), len(b.prepares), len(b.sent)
				again, err := create()
				if again != c || err != turn.Capacity {
					t.Fatal("replay of an unqueued turn changed its answer", again == c, err)
				}
				if j.count() != writes || len(b.prepares) != prepares || len(b.sent) != sent {
					t.Fatal("replay made an effect", j.count()-writes)
				}
			}
			refused()
			if _, err := cancelOn(s, ctx, queued[0].handle, queued[0].handle.fixed.OperationID); err != nil {
				t.Fatal(err)
			}
			refused() // Free space queues nothing by itself.
			applyOK(t, s, c.handle, Change{Action: Enqueue})
			writes := j.count()
			if again, err := create(); again != c || err != nil || j.count() != writes {
				t.Fatal("replay of a queued turn still refused", again == c, err)
			}
		})
	}
}

// unlockGate runs released each time the owner lets its gate go, which covers
// every point where another writer can enter.
type unlockGate struct {
	domainowner.Gate
	released func()
}

func (g *unlockGate) Unlock() {
	g.Gate.Unlock()
	if f := g.released; f != nil {
		g.released = nil
		f()
		g.released = f
	}
}

func TestConversationReplayNeverSucceedsBeforeTheTurnIsQueued(t *testing.T) {
	for _, kind := range []string{"first", "followup"} {
		t.Run(kind, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			operation := input("1").Binding.OperationID
			create := func() (*Conversation, error) { return createOn(s, ctx, input("1")) }
			if kind == "followup" {
				previous, next := completedFirst(t, s, b)
				operation = next.Binding.OperationID
				create = func() (*Conversation, error) { return followOn(s, ctx, previous, next) }
			}
			gate := &unlockGate{Gate: s.deps.Gate}
			s.deps.Gate = gate
			held, writing := 0, 0
			gate.released = func() {
				h := s.handles[operation]
				if h == nil {
					return
				}
				view, err := s.queue.Snapshot(identity(h.fixed))
				if err != nil || view.Phase != turn.Admitted {
					return
				}
				c, err := create()
				if err != Busy || c != nil && c != h.conversation {
					t.Fatal("replay of a turn still being queued", c != nil, err)
				}
				if c == nil {
					writing++
				} else {
					held++
				}
			}
			writes := j.count()
			c, err := create()
			gate.released = nil
			if c == nil || err != nil || j.count() != writes+2 {
				t.Fatal("concurrent replay changed the first call", err, j.count()-writes)
			}
			if held == 0 || writing == 0 {
				t.Fatal("a queueing point was not replayed", held, writing)
			}
			if again, err := create(); again != c || err != nil {
				t.Fatal("replay of a queued turn refused", err)
			}
		})
	}
}

// Two exact calls can both find no turn. Whoever admits second replays the
// first one's turn: it is not a conflict and queues nothing itself.
func TestConversationExactCallOvertakenByItsTwinReplaysIt(t *testing.T) {
	for _, full := range []bool{false, true} {
		s, b, j, _ := conversationOwner(t)
		ctx := context.Background()
		if full {
			for n := range turn.MaxPending {
				if _, err := createOn(s, ctx, input(fmt.Sprintf("queued-%d", n))); err != nil {
					t.Fatal(n, err)
				}
			}
		}
		gate := &unlockGate{Gate: s.deps.Gate}
		s.deps.Gate = gate
		var twin *Conversation
		var twinErr error
		writes := 0
		gate.released = func() {
			if twin == nil {
				twin, twinErr = createOn(s, ctx, input("1"))
				writes = j.count()
			}
		}
		c, err := createOn(s, ctx, input("1"))
		gate.released = nil
		if twin == nil || c != twin || err != twinErr || full != (err == turn.Capacity) || j.count() != writes || len(b.sent) != 0 {
			t.Fatal("overtaken call did not replay its twin", c == twin, err, twinErr, j.count()-writes)
		}
	}
	s, _, _, _ := conversationOwner(t)
	gate := &unlockGate{Gate: s.deps.Gate}
	s.deps.Gate = gate
	raced := false
	gate.released = func() {
		if !raced {
			raced = true
			other := input("1")
			other.Prompt = "another prompt"
			if _, err := createOn(s, context.Background(), other); err != nil {
				t.Fatal(err)
			}
		}
	}
	c, err := createOn(s, context.Background(), input("1"))
	gate.released = nil
	if c != nil || !errors.Is(err, turn.Conflict) {
		t.Fatal("a different call was taken for a replay", err)
	}
}

// Busy with a replay means its creator is still queueing. A creator that gives
// up because another write held the owner must not leave that answer behind.
func TestConversationCreatorThatGaveUpIsNotStillBusy(t *testing.T) {
	s, _, _, _ := conversationOwner(t)
	ctx := context.Background()
	other, err := createOn(s, ctx, input("other"))
	if err != nil {
		t.Fatal(err)
	}
	gate := &unlockGate{Gate: s.deps.Gate}
	s.deps.Gate = gate
	operation := input("1").Binding.OperationID
	var held *mutation
	gate.released = func() {
		h := s.handles[operation]
		if h == nil || held != nil || s.pending != nil {
			return
		}
		held, err = s.stage(ctx, other.handle, true, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
			after, err := q.Cancel(identity(other.handle.fixed), "cancel-other")
			return repo.JournalEntry{Binding: other.handle.fixed, Kind: "cancel", Before: before, After: after, Closed: true}, err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := createOn(s, ctx, input("1"))
	gate.released = nil
	if held == nil || c == nil || err != Unavailable {
		t.Fatal("creator was not refused by the other write", held != nil, c != nil, err)
	}
	if err := s.commit(ctx, held, true); err != nil {
		t.Fatal(err)
	}
	if again, err := createOn(s, ctx, input("1")); again != c || err != Unavailable {
		t.Fatal("replay still promises that the turn is being queued", err)
	}
}

type capturedIntent struct{ input []byte }

func (d *capturedIntent) Digest(raw []byte) (string, error) {
	d.input = append([]byte(nil), raw...)
	return digestOfBytes(raw), nil
}

func digestOfBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func goldenIntent() (turn.TurnBinding, conversation.Target) {
	binding := turn.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 3}
	target := conversation.Target{Required: selection.RequiredControls{Model: true}, Mode: conversation.OwnedSaved, ConversationID: "a<b>&c\u2028ж", PreviousUserTurnID: "user", PreviousReplyID: "reply", Selection: selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low"}}
	return binding, target
}

// The queued-turn identity is the digest of exactly these bytes.
func TestIntentDigestInputBytes(t *testing.T) {
	const want = `{"Version":1,"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":3},"Target":{"Required":{"Model":true,"Effort":false,"Mode":false,"Connector":false},"Mode":"owned-saved","ConversationID":"a\u003cb\u003e\u0026c\u2028ж","PreviousUserTurnID":"user","PreviousReplyID":"reply","Selection":{"Provider":"farol","Alias":"chatgpt","AccountID":"account","ModelID":"model","Effort":"low","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"Resolution":{"RequestedAlias":"","RequestedExecutor":"","RequestedEffort":"","RequestedMode":"","Resolved":{"Provider":"","Alias":"","AccountID":"","ModelID":"","Effort":"","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"ConfigSHA256":"","TranslationID":""}},"Prompt":"say \u003c\u0026\u003e \u2028 проверка"}`
	d := &capturedIntent{}
	binding, target := goldenIntent()
	s := &Service{deps: Dependencies{IntentDigests: d, Codec: codec.Lifecycle{}}}
	got, err := s.intentDigest(binding, target, "say <&> \u2028 проверка")
	if err != nil || string(d.input) != want || got != digestOfBytes([]byte(want)) {
		t.Fatalf("changed bytes: Intent %s %v", d.input, err)
	}
}

// unqueuedFollow admits a Follow whose queueing finds the journal held by
// another turn: it is admitted and nothing will ever start it.
func unqueuedFollow(t *testing.T, s *Service, j *journalFixture, previous *Conversation, in capability.ConversationInput) *Conversation {
	t.Helper()
	w := newOtherWriter(t, s, j)
	gate := s.deps.Gate
	s.deps.Gate = &unlockGate{Gate: gate, released: func() {
		if !w.started && s.pending == nil && s.handles[in.Binding.OperationID] != nil {
			w.start()
		}
	}}
	c, err := followOn(s, context.Background(), previous, in)
	if c == nil || err != Unavailable {
		t.Fatal("the Follow was not left unqueued", c, err)
	}
	w.finish()
	s.deps.Gate = gate
	return c
}

func secondFollowInput() capability.ConversationInput {
	i := followInput()
	i.Binding.TurnID, i.Binding.OperationID = "turn-3", "operation-3"
	i.Prompt = "Return the other fixture nonce."
	return i
}

func TestFollowTakesThePlaceOfASuccessorThatWasNeverQueued(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%t", cancelled), func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			previous, in := completedFirst(t, s, b)
			lost := unqueuedFollow(t, s, j, previous, in)
			if cancelled {
				if _, err := cancelOn(s, ctx, lost.handle, lost.handle.fixed.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			retried := func() {
				t.Helper()
				writes := j.count()
				again, err := followOn(s, ctx, previous, in)
				if again != lost || err != Unavailable || j.count() != writes {
					t.Fatal("exact retry of the unqueued Follow changed its answer", again == lost, err)
				}
			}
			retried()
			assertFollowState(t, previous, [5]bool{true, true, true, true, true})
			sends := len(b.sent)
			next, err := followOn(s, ctx, previous, secondFollowInput())
			if err != nil || next == nil {
				t.Fatal("the unqueued Follow kept the conversation", err)
			}
			assertFollowState(t, previous, [5]bool{true, true, true, true, false})
			retried()
			// The replaced turn can no longer be queued or sent by anyone.
			writes := j.count()
			if _, err := applyOn(s, ctx, lost.handle, Change{Action: Enqueue}); err != turn.Transition || j.count() != writes {
				t.Fatal("the replaced turn was queued", err)
			}
			if err := lost.Send(ctx, 100); err == nil || j.count() != writes || len(b.sent) != sends {
				t.Fatal("the replaced turn was sent", err)
			}
			binding, err := prepareOn(s, ctx, 100)
			if err != nil || binding.Lease.Identity.OperationID != secondFollowInput().Binding.OperationID {
				t.Fatal("another turn took the view", binding, err)
			}
			if err := next.Send(ctx, 100); err != nil || len(b.sent) != sends+1 {
				t.Fatal(err, len(b.sent))
			}
		})
	}
}

// A successor keeps its place while its creator is still queueing it, and once
// anyone has queued it.
func TestFollowOverASuccessorThatMayStartStillConflicts(t *testing.T) {
	t.Run("queueing", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		ctx := context.Background()
		previous, in := completedFirst(t, s, b)
		gate := s.deps.Gate
		asked := false
		s.deps.Gate = &unlockGate{Gate: gate, released: func() {
			if !asked && s.pending == nil && s.handles[in.Binding.OperationID] != nil {
				asked = true
				writes := j.count()
				if c, err := followOn(s, ctx, previous, secondFollowInput()); c != nil || err != turn.Conflict || j.count() != writes {
					t.Fatal("a Follow overtook a queueing", c != nil, err)
				}
			}
		}}
		if _, err := followOn(s, ctx, previous, in); err != nil || !asked {
			t.Fatal(asked, err)
		}
	})
	t.Run("queued by another writer", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		ctx := context.Background()
		previous, in := completedFirst(t, s, b)
		lost := unqueuedFollow(t, s, j, previous, in)
		applyOK(t, s, lost.handle, Change{Action: Enqueue})
		writes := j.count()
		if c, err := followOn(s, ctx, previous, secondFollowInput()); c != nil || err != turn.Conflict || j.count() != writes {
			t.Fatal("a Follow replaced a queued turn", c != nil, err)
		}
	})
}

func ownerReadProbe(t *testing.T, c *Conversation) []byte {
	t.Helper()
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	view, _ := s.queue.Snapshot(identity(h.fixed))
	probe := map[string]any{"revision": s.revision, "fence": s.fence, "unknown": s.unknown, "frozen": s.frozen, "retiring": s.retiring, "pending": s.pending != nil, "retired": s.retired != nil, "view": view, "fixed": h.fixed, "registered": s.handles[h.fixed.OperationID] == h, "closed": h.closed, "observing": h.observing, "prompt": h.prompt, "sourceSequence": h.sourceSequence, "unresolved": h.unresolvedCallID, "released": h.releasedRevision, "ack": h.ackRevision, "settled": h.settledRevision, "output": h.output, "frames": h.frames.Snapshot(), "provider": c.providerID, "verification": h.verification}
	encoded, err := json.Marshal(probe)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}
func assertOwnerReadUnchanged(t *testing.T, c *Conversation, before []byte) {
	t.Helper()
	if !bytes.Equal(before, ownerReadProbe(t, c)) {
		t.Fatal("read mutated owner state")
	}
}

// queueView is what the queue holds of the turn of c.
func queueView(t *testing.T, s *Service, c *Conversation) turn.Snapshot {
	t.Helper()
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	view, err := s.queue.Snapshot(identity(c.handle.fixed))
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestAConversationWithoutAHandleOwnsNoAdmission(t *testing.T) {
	var none *Conversation
	if none.AdmissionOwner() != nil || (&Conversation{}).AdmissionOwner() != nil {
		t.Fatal("forged owner")
	}
}
