//go:build darwin || linux

package engine

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Two answered turns stay readable in the two runs that follow, the second of
// them over a run that had no turn of its own. Neither sends anything, neither
// has a live turn of the first run, and a run that is retiring discloses no
// answer.
func TestNativeRetainedTwoTurnResultsSurviveCleanSuccessorsWithoutSend(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	list := func(e *engine) wire.ChatHistoryPage {
		t.Helper()
		return data[wire.ChatHistoryPage](t, "ChatHistoryPage", e.ok("chat.history.list", wire.ChatHistoryListRequest{}, ""))
	}
	if page := list(e); page.Total != 0 || page.Entries == nil {
		t.Fatalf("the history of a new profile: %+v", page)
	}
	p := &page{e: e}
	want := map[string]wire.ChatResult{}
	var handles []string
	var after *string
	for _, turn := range []string{"first", "second"} {
		handle := p.follows("create-"+turn, after)
		if outcome, _ := p.dispatches(handle, "send-"+turn, "submitted"); outcome.Status != "ok" {
			t.Fatalf("dispatch: %+v", outcome)
		}
		for _, kind := range []string{"accepted", "answer-delta", "completed"} {
			p.observes(handle.HandleId, kind, turn)
		}
		result := data[wire.ChatResult](t, "ChatResult", e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: handle.HandleId}, ""))
		if !result.Complete || result.Text != answered {
			t.Fatalf("result: %+v", result)
		}
		frames := data[wire.ChatFrames](t, "ChatFrames", e.ok("chat.conversation.events", wire.ChatEventsRequest{
			HandleId:      handle.HandleId,
			AfterSequence: "0",
		}, ""))
		for _, frame := range frames.Frames {
			e.ok("chat.conversation.frame.ack", wire.ChatFrameAck{
				HandleId: handle.HandleId,
				Sequence: frame.Sequence,
			}, "frame-"+turn+"-"+frame.Sequence)
		}
		e.ok("chat.conversation.result.ack", wire.ChatResultAck{
			HandleId: handle.HandleId,
			ResultId: result.ResultId,
		}, "result-ack-"+turn)
		p.observes(handle.HandleId, "quiescent", turn)
		want[handle.Binding.OperationId] = result
		handles, after = append(handles, handle.HandleId), &handle.HandleId
	}
	e.stop(t)
	if len(want) != 2 || p.sends != 2 {
		t.Fatalf("%d results after %d sends", len(want), p.sends)
	}
	for range 2 {
		next := &page{e: fx.start(t)}
		next.idle()
		history := list(next.e)
		if history.Offset != 0 || history.Total != 2 || len(history.Entries) != 2 {
			t.Fatalf("history: %+v", history)
		}
		for _, entry := range history.Entries {
			kept := data[wire.ChatHistoryResult](t, "ChatHistoryResult", next.e.ok("chat.history.result", entry.Key, ""))
			first, known := want[entry.Key.OperationId]
			if !known || kept.Key != entry.Key || kept.Binding != entry.Binding || kept.Binding.BackendGeneration != e.ctx.BackendGeneration ||
				kept.ResultId != first.ResultId || kept.ConversationId != first.ConversationId || kept.UserTurnId != first.UserTurnId ||
				kept.ReplyId != first.ReplyId || kept.Text != first.Text || !kept.Complete || !kept.Acknowledged {
				t.Fatalf("kept: %+v, first read as %+v", kept, first)
			}
		}
		for _, handle := range handles {
			next.forgets(handle, "send-again-"+handle)
		}
		if next.sends != 0 {
			t.Fatalf("%d sends by a later run", next.sends)
		}
		handoff := "handoff-" + next.e.ctx.BackendGeneration
		prepared := data[wire.CoreRetirementPrepared](t, "CoreRetirementPrepared",
			next.e.ok("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: handoff}, "retire-"+handoff))
		if got := next.e.call("chat.history.result", history.Entries[0].Key, ""); got.Status == "ok" || len(got.Data) != 0 {
			t.Fatalf("a retiring run disclosed an answer: %+v", got)
		}
		next.e.leave(t, prepared)
	}
}
