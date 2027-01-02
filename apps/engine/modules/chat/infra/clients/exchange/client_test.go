package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type browserReplyResult struct {
	reply browser.Reply
	err   error
}

// configured is the exchange of one backend as the engine builds it.
func configured() Config {
	return Config{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		ValidID:           envelope.ValidID,
		NewID:             envelope.NewID,
	}
}

func exchangeFixture(t *testing.T) (*Client, context.CancelFunc, browser.SendCommand) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := New(ctx, configured())
	if err != nil {
		t.Fatal(err)
	}
	binding := turn.Binding{
		Reservation: turn.Reservation{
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
			Ordinal:           4,
			Generation:        9007199254740995,
		},
		Document: turn.Document{
			ProviderState:      "bound",
			ViewID:             "view",
			ViewGeneration:     2,
			DocumentGeneration: 3,
			ConversationID:     "conversation",
		},
	}
	command := browser.SendCommand{
		Binding: binding,
		Verification: browser.SendVerification{
			Binding: binding,
			Pinned: selection.Selection{
				Provider:         "farol",
				Alias:            "chatgpt",
				AccountID:        "account",
				ModelID:          "model",
				Effort:           "high",
				Mode:             "instant",
				ConnectorID:      "connector",
				ConnectorGrantID: "grant",
			},
			Required: selection.RequiredControls{Model: true},
			Observed: selection.Facts{
				Model: selection.ControlFact{
					Source:  "public-control",
					Value:   "model",
					Literal: "model",
				},
				Effort:           selection.ControlFact{Source: "unknown"},
				Mode:             selection.ControlFact{Source: "unknown"},
				Connector:        selection.ControlFact{Source: "unknown"},
				ObservedAtMillis: 1,
			},
			IntentDigest: strings.Repeat("a", 64),
			EvidenceID:   "evidence",
		},
		IntentDigest:   strings.Repeat("a", 64),
		Prompt:         "Useful text 🪔",
		DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli()),
	}
	return b, cancel, command
}

func beginBrowserCall(b *Client, ctx context.Context, c browser.Command) <-chan browserReplyResult {
	done := make(chan browserReplyResult, 1)
	go func() {
		v, err := b.Exchange(ctx, c)
		done <- browserReplyResult{
			reply: v,
			err:   err,
		}
	}()
	return done
}

func awaitBrowserCall(t *testing.T, done <-chan browserReplyResult) browserReplyResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(time.Second):
		t.Fatal("browser exchange retained completed call")
		return browserReplyResult{}
	}
}

func nextBrowserCall(t *testing.T, b *Client) *clientport.Handout {
	t.Helper()
	call, err := b.FindNext(context.Background(), uint64(time.Now().Add(time.Second).UnixMilli()))
	if err != nil || call == nil {
		t.Fatalf("missing command: %v", err)
	}
	return call
}

func complete(b *Client, reply wire.BrowserReply) error {
	return b.Complete(clientport.CompleteParams{
		ID:   reply.CommandId,
		Kind: reply.Kind,
		Body: reply.Body,
	})
}

// browserDeadline passes after a set number of reads while no timer fires. The
// first read sits a little later, so a consumer that copies it as its own bound
// still leaves this context the earlier of the two.
type browserDeadline struct {
	context.Context
	at    time.Time
	reads atomic.Int64
	left  atomic.Int64
}

func (c *browserDeadline) Deadline() (time.Time, bool) {
	if c.reads.Add(1) == 1 {
		return c.at.Add(time.Millisecond), true
	}
	if c.left.Add(-1) < 0 {
		return time.Unix(0, 0), true
	}
	return c.at, true
}

func TestBrowserExchangeRootClosureSettlesAllWaiters(t *testing.T) {
	b, cancel, command := exchangeFixture(t)
	done := beginBrowserCall(b, context.Background(), command)
	nextBrowserCall(t, b)
	cancel()
	if awaitBrowserCall(t, done).err == nil {
		t.Fatal("closed root reported known provider result")
	}
}

// The owner requires work to be bounded by live calls, not by lifetime history.
// Drive more settled calls than the former 4096-command lifetime budget while
// one delivered Send stays in flight, then prove that call still settles from
// its own reply and that an old reply is still refused (never re-delivered).
func TestBrowserExchangeOutlivesFormerLifetimeCommandBudget(t *testing.T) {
	// Keep the held Send's real deadline contract, but let the 4100 exchanges
	// consume CPU without charging host scheduling delays to that deadline.
	synctest.Test(t, exerciseBrowserExchangeLifetimeBudget)
}

func exerciseBrowserExchangeLifetimeBudget(t *testing.T) {
	b, _, held := exchangeFixture(t)
	held.DeadlineMillis = uint64(time.Now().Add(14 * time.Second).UnixMilli())
	heldDone := beginBrowserCall(b, context.Background(), held)
	heldCall := nextBrowserCall(t, b)
	var first wire.BrowserReply
	for i := 0; i < 4100; i++ {
		observe := browser.ObserveCommand{
			Binding:        held.Binding,
			Limit:          1,
			DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli()),
		}
		done := beginBrowserCall(b, context.Background(), observe)
		call := nextBrowserCall(t, b)
		var body wire.BrowserObserve
		if call.Kind != "observe" || json.Unmarshal(call.Body, &body) != nil {
			t.Fatal("wrong canonical command")
		}
		raw, _ := json.Marshal(wire.BrowserObserved{
			Events: []wire.BrowserObservation{},
			Gap:    false,
		})
		reply := wire.BrowserReply{
			CommandId: call.ID,
			Kind:      "observe",
			Body:      raw,
		}
		if i == 0 {
			first = reply
		}
		if err := complete(b, reply); err != nil {
			t.Fatalf("settled call %d refused: %v", i, err)
		}
		if result := awaitBrowserCall(t, done); result.err != nil {
			t.Fatalf("settled call %d failed: %v", i, result.err)
		}
	}
	live := b.queue.State().Live
	if live != 1 {
		t.Fatalf("retained %d calls; only the in-flight call is live", live)
	}
	if complete(b, first) == nil {
		t.Fatal("settled reply was accepted again")
	}
	var send wire.BrowserSend
	if json.Unmarshal(heldCall.Body, &send) != nil {
		t.Fatal("invalid send body")
	}
	raw, _ := json.Marshal(wire.BrowserSent{
		Binding:        send.Binding,
		VerificationId: send.Verification.EvidenceId,
		Status:         "submitted",
		Code:           "",
	})
	if err := complete(b, wire.BrowserReply{
		CommandId: heldCall.ID,
		Kind:      "send",
		Body:      raw,
	}); err != nil {
		t.Fatal("in-flight call lost its reply slot:", err)
	}
	if result := awaitBrowserCall(t, heldDone); result.err != nil {
		t.Fatal(result.err)
	}
	if len(b.queue.State().Waiting) != 0 {
		t.Fatal("command redispatched")
	}
}

func browserError(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || err.Error() != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

// A runtime that closes is not a pipe that ended.
func TestBrowserExchangeOfAClosedRuntimeIsNotAGonePage(t *testing.T) {
	b, cancel, command := exchangeFixture(t)
	done := beginBrowserCall(b, context.Background(), command)
	nextBrowserCall(t, b)
	cancel()
	if result := awaitBrowserCall(t, done); result.err == nil || errors.Is(result.err, clientport.ErrPageGone) {
		t.Fatal(result.err)
	}
}

// attach is the first poll of a desktop, which finds nothing.
func attach(t *testing.T, b *Client) {
	t.Helper()
	if call, err := b.FindNext(context.Background(), uint64(time.Now().Add(100*time.Millisecond).UnixMilli())); call != nil || err != nil {
		t.Fatal(call, err)
	}
}

func bindingOf(t *testing.T, call *clientport.Handout) wire.BrowserBinding {
	t.Helper()
	var send wire.BrowserSend
	if err := json.Unmarshal(call.Body, &send); err != nil {
		t.Fatal(err)
	}
	return send.Binding
}
