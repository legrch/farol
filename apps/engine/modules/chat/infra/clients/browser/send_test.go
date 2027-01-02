package browser

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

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
			e.hook = func(_ context.Context, cmd browser.Command) (browser.Reply, error) {
				r := cmd.(browser.SendCommand)
				reply := browser.SentReply{
					Binding:        r.Binding,
					VerificationID: r.Verification.EvidenceID,
					Status:         "submitted",
				}
				switch fault {
				case "error":
					return nil, errors.New("private raw transport diagnostic")
				case "nil":
					return nil, nil
				case "type":
					return browser.PreparedReply{}, nil
				case "pointer":
					return &reply, nil
				case "binding":
					reply.Binding.Document.ViewGeneration++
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

func TestActualLifecycleUsesAdapterForSameConversationAndNoLostSendRetry(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "followup",
			true:  "lost-send",
		}[lost], func(t *testing.T) {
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
			if err != nil || nextBinding.Document.ConversationID != "conversation" || binding.Document.ConversationID != "" || nextBinding.Reservation.Generation != binding.Reservation.Generation+1 {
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
				if send, ok := command.(browser.SendCommand); ok {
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
				if !errors.Is(err, domain.ErrLifecycleUnavailable) || out == nil || *out != i.Binding || len(e.calls) != 0 {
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
				if next, err := prepareOn(s, ctx, deadline); err != nil || next.Reservation.Ordinal != 1 || next.Reservation.Identity.TaskID != "task-2" {
					t.Fatal(next, err)
				}
				return
			}
			if _, err := prepareOn(s, ctx, deadline); err != nil {
				t.Fatal(err)
			}
			wantErr, wantCode, wantCalls, wantSends := error(domain.ErrLifecycleUnavailable), "SEND_NOT_SENT", 2, 0
			switch moment {
			case "verify":
				expire()
				wantCalls = 1
			case "after-send":
				wantErr, wantCode, wantCalls, wantSends = nil, "SEND_OUTCOME_UNKNOWN", 3, 1
				answer := e.answer
				e.hook = func(ctx context.Context, command browser.Command) (browser.Reply, error) {
					if _, ok := command.(browser.SendCommand); ok {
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
					if _, ok := command.(browser.SendCommand); ok {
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
