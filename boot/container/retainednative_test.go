//go:build darwin || linux

package container

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// This peer answers the actual normal-runtime browser exchange. Only browser
// observations and host terminal/drain are fixtures; stores, lifecycle owners,
// retirement, and successor boot are real. No app, child process or provider runs.
type retainedNativePeer struct {
	t       *testing.T
	runtime *nativeRuntime
	sends   int
}

func (p *retainedNativePeer) nextCommand(ctx context.Context, deadline uint64) *wire.BrowserCommand {
	p.t.Helper()
	body, err := json.Marshal(wire.BrowserNext{DeadlineMillis: desktop.Decimal(deadline)})
	if err != nil {
		p.t.Fatal(err)
	}
	out, err := p.runtime.browser.Methods()["chat.browser.next"].Handle(ctx, desktop.Request{Body: body})
	if err != nil || out == nil || out.Status != "ok" {
		p.t.Fatal("missing browser command", err)
	}
	c := decodeChat[wire.BrowserNextResult](p.t, out.Data).Command
	if c == nil {
		p.t.Fatal("missing browser command")
	}
	return c
}

func (p *retainedNativePeer) reply(ctx context.Context, c *wire.BrowserCommand, body json.RawMessage) {
	p.t.Helper()
	raw, err := json.Marshal(wire.BrowserReply{CommandId: c.CommandId, Kind: c.Kind, Body: body})
	if err != nil {
		p.t.Fatal(err)
	}
	out, err := p.runtime.browser.Methods()["chat.browser.reply"].Handle(ctx, desktop.Request{OperationID: c.CommandId, Body: raw})
	if err != nil || out == nil || out.Status != "ok" {
		p.t.Fatalf("browser reply refused: %+v %v", out, err)
	}
}

func (p *retainedNativePeer) run(action func(uint64) error, kinds ...string) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	deadline := uint64(time.Now().Add(3 * time.Second).UnixMilli())
	done := make(chan error, 1)
	go func() { done <- action(deadline) }()
	for _, kind := range kinds {
		c := p.nextCommand(ctx, deadline)
		commandKind := kind
		if kind == "accepted" || kind == "answer-delta" || kind == "completed" || kind == "quiescent" {
			commandKind = "observe"
		}
		if c.Kind != commandKind {
			p.t.Fatalf("expected %s, got %s", commandKind, c.Kind)
		}
		var reply any
		switch c.Kind {
		case "prepare":
			r := decodeChat[wire.BrowserPrepare](p.t, c.Body)
			state, cid := "home", ""
			if r.Target.Mode == "owned-saved" {
				state, cid = "bound", "controlled-provider-conversation"
				if r.Target.ConversationId != cid {
					p.t.Fatal("follow changed conversation")
				}
			}
			reply = wire.BrowserPrepared{Saved: state == "bound", Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: state, Lease: r.Lease, ViewId: "controlled-view", ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationId: cid}}
		case "verify-send":
			r := decodeChat[wire.BrowserVerifySend](p.t, c.Body)
			reply = wire.BrowserVerified{Verification: wire.BrowserVerification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: controlledWireFacts(r.Requested), PreviousUserTurnId: r.PreviousUserTurnId, PreviousReplyId: r.PreviousReplyId, IntentDigest: r.IntentDigest, EvidenceId: "proof-" + r.Binding.Lease.Identity.OperationId}}
		case "send":
			r := decodeChat[wire.BrowserSend](p.t, c.Body)
			p.sends++
			reply = wire.BrowserSent{Binding: r.Binding, VerificationId: r.Verification.EvidenceId, Status: "submitted"}
		case "observe":
			r := decodeChat[wire.BrowserObserve](p.t, c.Body)
			e := wire.BrowserObservation{Binding: r.Binding, Sequence: desktop.Decimal(desktop.Uint(r.AfterSequence) + 1), ObservedAtMillis: desktop.Decimal(uint64(time.Now().UnixMilli())), Kind: kind, UserTurnId: "user-" + r.Binding.Lease.Identity.TurnId, ReplyId: "reply-" + r.Binding.Lease.Identity.TurnId}
			if kind == "accepted" && r.Binding.ProviderState == "home" {
				e.ProviderConversationId = "controlled-provider-conversation"
			}
			if kind == "answer-delta" {
				e.Text, e.SegmentId = "Retained answer for "+r.Binding.Lease.Identity.TurnId+" ☀", "segment-1"
			}
			reply = wire.BrowserObserved{Events: []wire.BrowserObservation{e}}
		}
		body, err := json.Marshal(reply)
		if err != nil {
			p.t.Fatal(err)
		}
		p.reply(ctx, c, body)
	}
	select {
	case err := <-done:
		if err != nil {
			p.t.Fatal(err)
		}
	case <-ctx.Done():
		p.t.Fatal("browser action outcome unknown; no replay")
	}
}

func decodeChat[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var out T
	if e := json.Unmarshal(raw, &out); e != nil {
		t.Fatal(e)
	}
	return out
}

// These facts are the explicit controlled peer oracle, not real DOM evidence.
func controlledWireFacts(s wire.BrowserSelection) wire.BrowserSelectionFacts {
	fact := func(v string) wire.BrowserControlFact {
		if v == "" {
			return wire.BrowserControlFact{Source: "unknown"}
		}
		return wire.BrowserControlFact{Source: "public-control", Value: v, Literal: v}
	}
	return wire.BrowserSelectionFacts{Model: fact(s.ModelId), Effort: fact(s.Effort), Mode: fact(s.Mode), Connector: fact(s.ConnectorId), ObservedAtMillis: desktop.Decimal(uint64(time.Now().UnixMilli()))}
}
