package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	exchangeclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/exchange"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type browserReplyResult struct {
	reply browser.Reply
	err   error
}

// exchangeFixture is the exchange as boot builds it, and a send it would take.
func exchangeFixture(t *testing.T) (*exchangeclient.Client, browser.SendCommand) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := exchangeclient.New(ctx, exchangeclient.Config{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		ValidID:           envelope.ValidID,
		NewID:             envelope.NewID,
	})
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
	return b, command
}

// served are the methods over page, opened as boot does.
func served(t *testing.T, page clientport.Mailbox) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(page).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.BrowserServiceNextProcedure, chatv1connect.BrowserServiceReplyProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened, page)
}

func beginBrowserCall(b *exchangeclient.Client, ctx context.Context, c browser.Command) <-chan browserReplyResult {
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

func nextBrowserCall(t *testing.T, b *exchangeclient.Client) *clientport.Handout {
	t.Helper()
	call, err := b.FindNext(context.Background(), uint64(time.Now().Add(time.Second).UnixMilli()))
	if err != nil || call == nil {
		t.Fatalf("missing command: %v", err)
	}
	return call
}

// The bubble's clock stands still while a call runs, so a slow machine cannot
// spend a short deadline before the call is admitted.
func TestBrowserExchangeMethods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, command := exchangeFixture(t)
		methods := served(t, b)
		next, reply := methods["chat.browser.next"], methods["chat.browser.reply"]
		if len(methods) != 2 || !next.Concurrent || reply.Concurrent || next.AfterReply != nil || reply.AfterReply != nil || next.PeerGone == nil || reply.PeerGone != nil {
			t.Fatal("method table changed")
		}
		if next.Lane != (envelope.Lane{
			Name: "browser",
			Body: "BrowserNext",
		}) || reply.Lane != (envelope.Lane{}) {
			t.Fatal("read lane changed", next.Lane, reply.Lane)
		}
		call := func(method envelope.Method, ctx context.Context, operation, body, status, code, data string) {
			t.Helper()
			out, err := method.Handle(ctx, envelope.Request{
				OperationID: operation,
				Body:        json.RawMessage(body),
			})
			if err != nil || out.Status != status || out.Code != code || string(out.Data) != data {
				t.Fatalf("outcome = %+v %v, want %s %s %s", out, err, status, code, data)
			}
		}
		invalid := func(method envelope.Method, ctx context.Context, operation, body string) {
			t.Helper()
			call(method, ctx, operation, body, "refused", "invalid_ingress_request", "")
		}
		soon := func() string {
			return `{"deadlineMillis":"` + envelope.Decimal(uint64(time.Now().Add(20*time.Millisecond).UnixMilli())) + `"}`
		}
		live := context.Background()
		invalid(next, live, "operation", soon())
		invalid(next, live, "", `{`)
		invalid(next, live, "", `{}`)
		invalid(next, live, "", `{"deadlineMillis":"1","deadlineMillis":"1"}`)
		call(next, live, "", `{"deadlineMillis":"1"}`, "unavailable", "browser_exchange_unavailable", "")
		call(next, live, "", soon(), "ok", "", `{}`)

		done := beginBrowserCall(b, live, browser.ObserveCommand{
			Binding:        command.Binding,
			Limit:          1,
			DeadlineMillis: command.DeadlineMillis,
		})
		out, err := next.Handle(live, envelope.Request{Body: json.RawMessage(`{"deadlineMillis":"` + envelope.Decimal(uint64(time.Now().Add(time.Second).UnixMilli())) + `"}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var result wire.BrowserNextResult
		if err := json.Unmarshal(out.Data, &result); err != nil || result.Command == nil || result.Command.Kind != "observe" {
			t.Fatal("command not delivered", err)
		}
		var observe wire.BrowserObserve
		if err := json.Unmarshal(result.Command.Body, &observe); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(wire.BrowserObserved{Events: []wire.BrowserObservation{}})
		id := result.Command.CommandId
		encoded, _ := json.Marshal(wire.BrowserReply{
			CommandId: id,
			Kind:      "observe",
			Body:      raw,
		})
		canceled, cancel := context.WithCancel(live)
		cancel()
		invalid(reply, live, "", string(encoded))
		invalid(reply, live, "other", string(encoded))
		// A call that left before it began reached nobody, so the reply still counts.
		if out, err := reply.Handle(canceled, envelope.Request{
			OperationID: id,
			Body:        encoded,
		}); out != nil || !errors.Is(err, context.Canceled) {
			t.Fatal("a reply of a call that ended", out, err)
		}
		invalid(reply, canceled, id, `{}`)
		call(reply, live, id, string(encoded), "ok", "", `{}`)
		if result := awaitBrowserCall(t, done); result.err != nil {
			t.Fatal(result.err)
		}
		call(reply, live, id, string(encoded), "refused", "browser_reply_refused", "")
	})
}
