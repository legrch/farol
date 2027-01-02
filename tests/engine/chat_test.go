//go:build darwin || linux

package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

const (
	answered     = "The status file says draft."
	conversation = "controlled-provider-conversation"
)

// page is the provider page the test drives for the desktop: it answers the
// commands the engine queues and keeps count of the physical Sends.
type page struct {
	e     *engine
	sends int
}

func soon(within time.Duration) string {
	return strconv.FormatInt(time.Now().Add(within).UnixMilli(), 10)
}

// command is the next one the engine queued, nil if none came within the wait.
// A Send is counted here, where the page receives it, whoever asked for it.
func (p *page) command(within time.Duration) *wire.BrowserCommand {
	p.e.t.Helper()
	next := p.e.ok("chat.browser.next", wire.BrowserNext{DeadlineMillis: soon(within)}, "")
	command := data[wire.BrowserNextResult](p.e.t, "BrowserNextResult", next).Command
	if command != nil && command.Kind == "send" {
		p.sends++
	}
	return command
}

// serve answers the next command, which must be of the given kind.
func serve[T any](p *page, kind string, reply func(T) any) {
	p.e.t.Helper()
	command := p.command(5 * time.Second)
	if command == nil || command.Kind != kind {
		p.e.t.Fatalf("the engine did not ask the page to %s: %+v", kind, command)
	}
	var asked T
	must(p.e.t, json.Unmarshal(command.Body, &asked))
	body, err := json.Marshal(reply(asked))
	must(p.e.t, err)
	p.e.ok("chat.browser.reply", wire.BrowserReply{
		CommandId: command.CommandId,
		Kind:      command.Kind,
		Body:      body,
	}, command.CommandId)
}

// observe is one read of the conversation on the page: it reports one fact.
func (p *page) observe(handle, kind string) {
	p.e.t.Helper()
	p.observes(handle, kind, "turn")
}

// observes is observe for a run of more than one turn, which turn names.
func (p *page) observes(handle, kind, turn string) {
	p.e.t.Helper()
	id := p.e.start("chat.conversation.observe", wire.ChatAction{
		HandleId:       handle,
		DeadlineMillis: soon(10 * time.Second),
	}, "observe-"+turn+"-"+kind)
	serve(p, "observe", func(asked wire.BrowserObserve) any {
		sequence, err := strconv.ParseUint(asked.AfterSequence, 10, 64)
		must(p.e.t, err)
		fact := wire.BrowserObservation{
			Binding:          asked.Binding,
			Sequence:         strconv.FormatUint(sequence+1, 10),
			ObservedAtMillis: soon(0),
			Kind:             kind,
			UserTurnId:       "user-" + asked.Binding.Lease.Identity.TurnId,
			ReplyId:          "reply-" + asked.Binding.Lease.Identity.TurnId,
		}
		if kind == "accepted" && asked.Binding.ProviderState == "home" {
			fact.ProviderConversationId = conversation
		}
		if kind == "answer-delta" {
			fact.Text, fact.SegmentId = answered, "segment-1"
		}
		return wire.BrowserObserved{Events: []wire.BrowserObservation{fact}}
	})
	if response := p.e.await(id); response.Result == nil || response.Result.Status != "ok" {
		p.e.t.Fatalf("observe %s: %+v %+v", kind, response.Result, response.Error)
	}
}

// controls are the facts the page shows for a selection.
func controls(selection wire.BrowserSelection) wire.BrowserSelectionFacts {
	fact := func(v string) wire.BrowserControlFact {
		if v == "" {
			return wire.BrowserControlFact{Source: "unknown"}
		}
		return wire.BrowserControlFact{
			Source:  "public-control",
			Value:   v,
			Literal: v,
		}
	}
	return wire.BrowserSelectionFacts{
		Model:            fact(selection.ModelId),
		Effort:           fact(selection.Effort),
		Mode:             fact(selection.Mode),
		Connector:        fact(selection.ConnectorId),
		ObservedAtMillis: soon(0),
	}
}

// turn is one chat turn up to its Send, which the page answers with status.
func (p *page) turn(status string) wire.ChatHandle {
	t := p.e.t
	t.Helper()
	selection := wire.BrowserSelection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountId: "controlled-account",
		ModelId:   "controlled-model",
		Effort:    "low",
		Mode:      "standard",
	}
	created := data[wire.ChatHandle](t, "ChatHandle", p.e.ok("chat.conversation.create", wire.ChatCreate{
		Required: wire.BrowserRequiredControls{
			Model:  true,
			Effort: true,
			Mode:   true,
		},
		SessionId: "session",
		Prompt:    "What does the status file say?",
		Selection: selection,
		Resolution: wire.BrowserResolution{
			RequestedAlias:    "chatgpt",
			RequestedExecutor: "browser",
			RequestedEffort:   "low",
			RequestedMode:     "standard",
			ConfigSHA256:      buildID,
			TranslationId:     "configured",
			Resolved:          selection,
		},
	}, "create"))

	// The first progress gives the queued turn its page and sends it, and the engine
	// drives the page only as its browser half is asked to.
	dispatched := p.dispatch(created.HandleId, "send")
	serve(p, "prepare", func(asked wire.BrowserPrepare) any {
		return wire.BrowserPrepared{
			Readiness: "ready",
			Binding: wire.BrowserBinding{
				ProviderState:      "home",
				Lease:              asked.Lease,
				ViewId:             "controlled-view",
				ViewGeneration:     asked.Lease.SlotGeneration,
				DocumentGeneration: asked.Lease.SlotGeneration,
			},
		}
	})
	serve(p, "verify-send", func(asked wire.BrowserVerifySend) any {
		return wire.BrowserVerified{Verification: wire.BrowserVerification{
			Binding:            asked.Binding,
			Pinned:             asked.Requested,
			Required:           asked.Required,
			Observed:           controls(asked.Requested),
			PreviousUserTurnId: asked.PreviousUserTurnId,
			PreviousReplyId:    asked.PreviousReplyId,
			IntentDigest:       asked.IntentDigest,
			EvidenceId:         "proof-" + asked.Binding.Lease.Identity.OperationId,
		}}
	})
	serve(p, "send", func(asked wire.BrowserSend) any {
		return wire.BrowserSent{
			Binding:        asked.Binding,
			VerificationId: asked.Verification.EvidenceId,
			Status:         status,
		}
	})
	// The page keeps reading while the call is under way, as the desktop does: a
	// second Send of the same call would reach it here.
	p.idle()
	p.done(dispatched)
	return created
}

// dispatch asks for the progress of a turn, which sends a queued one.
func (p *page) dispatch(handle, operation string) string {
	p.e.t.Helper()
	return p.e.start("chat.conversation.observe", action(handle), operation)
}

func action(handle string) wire.ChatAction {
	return wire.ChatAction{
		HandleId:       handle,
		DeadlineMillis: soon(10 * time.Second),
	}
}

func (p *page) done(id string) {
	p.e.t.Helper()
	if response := p.e.await(id); response.Result == nil || response.Result.Status != "ok" {
		p.e.t.Fatalf("%+v %+v", response.Result, response.Error)
	}
}

// repeats requires that another progress of a turn that is over asks the page for
// nothing and is done. The page is read while the engine holds the request: a step
// that it took up would wait there for the page.
func (p *page) repeats(handle, operation string) {
	p.e.t.Helper()
	asked := p.dispatch(handle, operation)
	p.idle()
	p.done(asked)
}

// quiet is another progress of an answered turn: it looks at the page, which has no
// news, and sends nothing.
func (p *page) quiet(handle, operation string) {
	p.e.t.Helper()
	asked := p.dispatch(handle, operation)
	serve(p, "observe", func(wire.BrowserObserve) any { return wire.BrowserObserved{Events: []wire.BrowserObservation{}} })
	p.done(asked)
}

// forgets requires that a later run, asked for a turn of an earlier one, asks
// the page for nothing and refuses the handle.
func (p *page) forgets(handle, operation string) {
	t := p.e.t
	t.Helper()
	asked := p.dispatch(handle, operation)
	p.idle()
	if got := p.e.outcome(asked); got.Status != "refused" || value(got.Code) != "invalid_ingress_request" {
		t.Fatalf("a later run knows an earlier turn: %s %s", got.Status, value(got.Code))
	}
}

// idle requires that nothing is queued for the page. Only an absence waits out
// the window; the engine refuses one that a loaded machine can outlive.
func (p *page) idle() {
	p.e.t.Helper()
	if command := p.command(time.Second); command != nil {
		p.e.t.Fatalf("the engine asked the page to %s", command.Kind)
	}
}

// One chat turn: its Send, a tool call of the provider through the connector, the
// answer read from the page. The desktop loses the answer before it could
// acknowledge it and reads it again; the next run reads it from history; the
// message was sent once.
func TestAChatTurnIsAnsweredAndALostAnswerIsReadAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	p := &page{e: e}
	turn := p.turn("submitted")

	// The provider's tool call of this turn.
	c := e.connect()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("the tool read %q", got.Text)
	}

	p.observe(turn.HandleId, "accepted")
	p.observe(turn.HandleId, "answer-delta")
	frames := data[wire.ChatFrames](t, "ChatFrames", e.ok("chat.conversation.events", wire.ChatEventsRequest{
		HandleId:      turn.HandleId,
		AfterSequence: "0",
	}, ""))
	for _, frame := range frames.Frames {
		e.ok("chat.conversation.frame.ack", wire.ChatFrameAck{
			HandleId: turn.HandleId,
			Sequence: frame.Sequence,
		}, "frame-"+frame.Sequence)
	}
	p.observe(turn.HandleId, "completed")
	read := func() wire.ChatResult {
		t.Helper()
		return data[wire.ChatResult](t, "ChatResult", e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: turn.HandleId}, ""))
	}
	result := read()
	if !result.Complete || result.Acknowledged || result.Text != answered || result.ConversationId != conversation {
		t.Fatalf("answer: %+v", result)
	}
	if again := read(); again.ResultId != result.ResultId || again.Text != answered {
		t.Fatalf("read again: %+v", again)
	}
	p.quiet(turn.HandleId, "send-after-answer")
	e.ok("chat.conversation.result.ack", wire.ChatResultAck{
		HandleId: turn.HandleId,
		ResultId: result.ResultId,
	}, "result-ack")
	p.observe(turn.HandleId, "quiescent")

	e.stop(t)
	next := &page{e: fx.start(t)}
	next.idle()
	history := data[wire.ChatHistoryPage](t, "ChatHistoryPage", next.e.ok("chat.history.list", wire.ChatHistoryListRequest{}, ""))
	if len(history.Entries) != 1 || history.Entries[0].ResultId != result.ResultId {
		t.Fatalf("history: %+v", history)
	}
	kept := data[wire.ChatHistoryResult](t, "ChatHistoryResult", next.e.ok("chat.history.result", history.Entries[0].Key, ""))
	if kept.Text != answered || !kept.Complete || p.sends+next.sends != 1 {
		t.Fatalf("kept: %+v after %d sends", kept, p.sends+next.sends)
	}
}

// A Send the page did not answer is not proven: the turn stays unknown, nothing
// is read into it and the message is never sent again, in this run or the next.
// That a repeated progress answers what the first did, byte for byte, is
// TestNativeCLIChatUnknownAcceptanceCannotSendAgain; the turn itself refuses a
// second Send in lifecycle.TestLostSendReplyIsStickyAndNeverResends.
func TestASendWithNoAnswerStaysUnknownAndIsNeverSentAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	p := &page{e: e}
	turn := p.turn("unknown")
	p.repeats(turn.HandleId, "send-again")
	// What is left is read, and says that it is not known.
	named := wire.ChatHandleRequest{HandleId: turn.HandleId}
	if got := data[wire.ChatState](t, "ChatState", e.ok("chat.conversation.state", named, "")); got.Phase != "unknown" || got.LifecycleSettled || got.FollowReady {
		t.Fatalf("state: %+v", got)
	}
	result := data[wire.ChatResult](t, "ChatResult", e.ok("chat.conversation.result", named, ""))
	if result.Code != "SEND_OUTCOME_UNKNOWN" || result.Complete || result.Text != "" {
		t.Fatalf("result: %+v", result)
	}
	// Nothing observed later can turn it into an answer.
	p.repeats(turn.HandleId, "observe-unknown")
	if again := data[wire.ChatResult](t, "ChatResult", e.ok("chat.conversation.result", named, "")); again.Code != result.Code || again.Complete {
		t.Fatalf("result: %+v", again)
	}

	e.kill(t)
	next := &page{e: fx.start(t)}
	next.forgets(turn.HandleId, "send-after-restart")
	if p.sends+next.sends != 1 {
		t.Fatalf("%d sends", p.sends+next.sends)
	}
}

// A saved conversation that no run could use does not close the profile: the
// start sets the file aside as it was, says so until the desktop has asked
// again and serves a new conversation, and the turns of other tasks are
// untouched.
func TestADamagedSavedConversationIsSetAsideAndAnotherStarts(t *testing.T) {
	t.Parallel()
	const damaged = `{"schema":1,"state":"retained","operationId":"cut`
	fx := newFixture(t)
	directory := filepath.Join(fx.state, "chatgpt-conversation")
	must(t, os.MkdirAll(directory, 0o700))
	must(t, os.WriteFile(filepath.Join(directory, "chatgpt-conversation.json"), []byte(damaged), 0o600))

	recover := func(e *engine, operation string) wire.ChatSaved {
		t.Helper()
		return data[wire.ChatSaved](t, "ChatSaved", e.ok("chat.conversation.recover", wire.ChatSavedRecover{}, operation))
	}
	told := func(saved wire.ChatSaved) bool { return saved.SetAside != nil && *saved.SetAside }
	kept := func(name string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil || string(raw) != damaged {
			t.Fatalf("set aside: %q %v", raw, err)
		}
	}

	// The app dies before it could show what the first answer said.
	e := fx.start(t)
	first := recover(e, "recover")
	if first.View != "new" || first.Refusal != nil || !told(first) {
		t.Fatalf("recovered: %+v", first)
	}
	kept("chatgpt-conversation.set-aside-1.untold.json")
	e.ok("chat.history.list", wire.ChatHistoryListRequest{}, "")
	e.kill(t)

	// The next run says it, and keeps that it was once it is asked again.
	next := fx.start(t)
	if again := recover(next, "recover-next"); again.View != "new" || !told(again) {
		t.Fatalf("after the kill: %+v", again)
	}
	recover(next, "shown")
	kept("chatgpt-conversation.set-aside-1.json")
	next.ok("chat.conversation.remove", wire.Empty{}, "reset")
	// A run that began after a kill offers no retirement: it just ends.
	next.end(t)

	last := fx.start(t)
	if after := recover(last, "recover-last"); after.View != "new" || told(after) {
		t.Fatalf("told twice: %+v", after)
	}
}
