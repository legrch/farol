package continuity

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/session"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// desktopAnswers takes one ask through the methods and answers it.
func (d *desktopSide) serveAsk(reply func(wire.ChatSessionAsk) wire.ChatSessionAnswer) chan wire.ChatSessionAsk {
	seen := make(chan wire.ChatSessionAsk, 1)
	go func() {
		var next wire.ChatSessionNext
		for next.Ask == nil {
			next = wire.ChatSessionNext{}
			d.call("chat.session.next", wire.Empty{}, &next)
		}
		answer := reply(*next.Ask)
		answer.Ask = next.Ask.Ask
		seen <- *next.Ask
		d.want("chat.session.answer", answer, "ok", "")
	}()
	return seen
}

func TestPorts(t *testing.T) {
	d := serve(t)
	d.open()
	pages, fences, codec := d.owner.ports.Pages, d.owner.ports.Fences, d.owner.ports.Codec
	ctx := context.Background()
	binding := session.Binding{TaskID: "task"}
	ref := client.PageRef{Binding: binding, OperationID: "op", Source: session.RetainedAgent, URL: "https://x/c/1"}
	original := session.Original{OperationID: "op", Binding: binding, Source: session.RetainedAgent,
		SourceBoundary: "b", Variant: session.CompactionItem, History: []any{"one"}}
	yes := true
	word := func(v string) *string { return &v }

	seen := d.serveAsk(func(wire.ChatSessionAsk) wire.ChatSessionAnswer {
		return wire.ChatSessionAnswer{Code: word("COMPACTION_BUDGET_EXCEEDED")}
	})
	code, err := pages.Check(ctx, original)
	if ask := <-seen; err != nil || code != "COMPACTION_BUDGET_EXCEEDED" || ask.Kind != "check" || *ask.Length != 7 || *ask.Boundary != "b" {
		t.Fatal(code, err, ask)
	}

	seen = d.serveAsk(func(wire.ChatSessionAsk) wire.ChatSessionAnswer {
		return wire.ChatSessionAnswer{Found: &yes, Current: word("u")}
	})
	view, found, err := pages.Open(ctx, ref)
	if ask := <-seen; err != nil || !found || view.Current != "u" || *ask.Url != ref.URL || *ask.Task != "task" {
		t.Fatal(view, found, err)
	}

	// The submit reads the history by parts, records before it sends and
	// uploads its output.
	var turns []client.PageTurn
	seen = d.serveAsk(func(ask wire.ChatSessionAsk) wire.ChatSessionAnswer {
		var data wire.ChatSessionData
		d.call("chat.session.source.read", wire.ChatSessionRead{Ask: ask.Ask}, &data)
		if history, _ := base64.StdEncoding.DecodeString(data.Data); string(history) != `["one"]` {
			t.Error(string(history))
		}
		d.want("chat.session.note", wire.ChatSessionNote{Ask: ask.Ask, UserId: word("user"), Url: word("u")}, "ok", "")
		upload := d.upload("ask:"+ask.Ask, `{"output":"out","facts":{"receipts":["r"],"carriedWork":[{"description":"d","evidenceRefs":["r"]}],"unresolved":[{"operationRef":"o","description":"d"}]}}`)
		return wire.ChatSessionAnswer{State: word("completed"), Upload: &upload}
	})
	said, err := pages.Send(ctx, ref, original, func(turn client.PageTurn) error {
		turns = append(turns, turn)
		return nil
	})
	<-seen
	if err != nil || said.Output != "out" || said.Facts.Receipts[0] != "r" || said.Facts.CarriedWork[0].EvidenceRefs[0] != "r" ||
		said.Facts.Unresolved[0].OperationRef != "o" || len(turns) != 1 || turns[0] != (client.PageTurn{UserID: "user", URL: "u"}) {
		t.Fatal(said, err, turns)
	}

	// A record that fails grants nothing, and an unproven one is not a refusal.
	for status, failed := range map[string]error{"refused": failure.New(failure.Refused, "X"), "unknown": errors.New("unclassified")} {
		seen = d.serveAsk(func(ask wire.ChatSessionAsk) wire.ChatSessionAnswer {
			if got := d.call("chat.session.note", wire.ChatSessionNote{Ask: ask.Ask}, nil); got.Status != status {
				t.Error(status, got.Status)
			}
			return wire.ChatSessionAnswer{Failed: &yes}
		})
		if _, err := pages.Send(ctx, ref, original, func(client.PageTurn) error { return failed }); err == nil {
			t.Fatal("a failed submit is unknown")
		}
		<-seen
	}

	seen = d.serveAsk(func(wire.ChatSessionAsk) wire.ChatSessionAnswer {
		upload := "404"
		return wire.ChatSessionAnswer{State: word("completed"), Upload: &upload}
	})
	if _, err := pages.Observe(ctx, ref, original, client.PageTurn{UserID: "user"}); err == nil {
		t.Fatal("a completed turn without its output is unknown")
	}
	if ask := <-seen; ask.Kind != "observe" || *ask.UserId != "user" {
		t.Fatal(ask)
	}

	for kind, run := range map[string]func() error{
		"reset":   func() error { _, err := pages.Reset(ctx, ref); return err },
		"dispose": func() error { return pages.Dispose(ctx, ref) },
		"raise":   func() error { return fences.Raise(ctx, "op", "task") },
		"lower":   func() error { return fences.Lower(ctx, "op") },
		"release": func() error { return fences.Release(ctx, "task") },
		"reconcile": func() error {
			return fences.Reconcile(ctx, []client.FencedSummary{{OperationID: "op", TaskID: "task"}})
		},
		"handoff": func() error {
			replacement, refusal, err := codec.Build(session.HostCompaction{}, session.Envelope{OperationID: "op"}, session.HandoffLimits{})
			if err == nil && (replacement == nil || refusal != "") {
				return errors.New("handoff")
			}
			return err
		},
	} {
		for _, failed := range []bool{false, true} {
			seen = d.serveAsk(func(wire.ChatSessionAsk) wire.ChatSessionAnswer {
				return wire.ChatSessionAnswer{Failed: &failed}
			})
			if err := run(); (err != nil) != failed {
				t.Fatal(kind, failed, err)
			}
			if ask := <-seen; ask.Kind != kind {
				t.Fatal(kind, ask.Kind)
			}
		}
	}
	if fences.Reconcile(ctx, make([]client.FencedSummary, fencedMaximum+1)) == nil {
		t.Fatal("too many fences are not cut")
	}
	d.want("chat.session.note", wire.ChatSessionNote{Ask: "999"}, "refused", "context_ask_unknown")
	d.want("chat.session.answer", wire.ChatSessionAnswer{Ask: "999"}, "refused", "context_ask_unknown")
	d.want("chat.session.source.read", wire.ChatSessionRead{Ask: "999"}, "refused", "context_ask_unknown")
}
