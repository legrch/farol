package browser

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func TestObserveRejectsBoundsAndCopiesReturnedEvents(t *testing.T) {
	for _, fault := range []string{"binding", "sequence", "kind", "utf8", "text-size", "page-size", "count", "ids", "gap"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
				r := cmd.(bridge.ObserveCommand)
				event := bridge.Observation{Binding: r.Binding, Sequence: 1, Kind: "answer-delta", Text: "x", UserTurnID: "u", ReplyID: "r", SegmentID: "s"}
				reply := bridge.ObservedReply{Events: []bridge.Observation{event}}
				switch fault {
				case "binding":
					reply.Events[0].Binding.Lease.SlotGeneration++
				case "sequence":
					reply.Events[0].Sequence = 2
				case "kind":
					reply.Events[0].Kind = "eval"
				case "utf8":
					reply.Events[0].Text = string([]byte{255})
				case "text-size":
					reply.Events[0].Text = strings.Repeat("x", browser.MaxObserveTextBytes+1)
				case "page-size":
					event.Text = strings.Repeat("x", browser.MaxObserveTextBytes)
					reply.Events = make([]bridge.Observation, 5)
					for n := range reply.Events {
						reply.Events[n] = event
						reply.Events[n].Sequence = uint64(n + 1)
					}
				case "count":
					reply.Events = make([]bridge.Observation, 129)
				case "ids":
					reply.Events[0].ReplyID = strings.Repeat("x", 121)
				case "gap":
					reply.Gap = true
				}
				return reply, nil
			}
			if result, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), DeadlineMillis: deadline}); result != nil || err != Unsettled || len(e.calls) != 1 {
				t.Fatal("malformed observe accepted")
			}
		})
	}
	a, e, _ := adapterFixture(t)
	events := []bridge.Observation{{Binding: bindingFromPort(bindingFixture()), Sequence: 1, Kind: "answer-delta", Text: "original", UserTurnID: "u", ReplyID: "r", SegmentID: "s"}}
	e.hook = func(context.Context, bridge.Command) (bridge.Reply, error) {
		return bridge.ObservedReply{Events: events}, nil
	}
	reply, err := a.Observe(browser.ObserveRequest{Binding: bindingFixture(), DeadlineMillis: deadline})
	if err != nil {
		t.Fatal(err)
	}
	events[0].Text = "changed"
	events[0].Binding.ViewGeneration++
	if reply.Events[0].Text != "original" || reply.Events[0].Binding != bindingFixture() {
		t.Fatal("reply retained mutable exchange slice")
	}
}
