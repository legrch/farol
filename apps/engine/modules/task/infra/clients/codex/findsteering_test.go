package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/pkg/websocket"
)

func TestSourceOnlySteeredReadsTheWholeTurn(t *testing.T) {
	agent := map[string]any{
		"id":   "item-agent",
		"type": "agentMessage",
		"text": "op-steer",
	}
	opening, other, sent := userMessage("op-start", "start"), userMessage(nil, "owner"), userMessage("op-steer", "more")
	cases := map[string]struct {
		pages []any
		found bool
		reads int
	}{
		"among the first items": {pages: []any{itemPage(nil, opening, agent, sent)}, found: true, reads: 1},
		"on a later page": {
			pages: []any{itemPage("two", opening, agent), itemPage("three", other), itemPage(nil, sent)},
			found: true,
			reads: 3,
		},
		"before the end":  {pages: []any{itemPage("two", sent)}, found: true, reads: 1},
		"not in the turn": {pages: []any{itemPage("two", opening, other), itemPage(nil, agent)}, reads: 2},
		"an empty turn":   {pages: []any{itemPage(nil)}, reads: 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			turnItems(f, tc.pages...)
			message, err := c.FindSteering(context.Background(), clientport.FindSteeringParams{
				Binding:   c.selection.Binding,
				Turn:      completeRef(),
				MessageID: "op-steer",
			})
			found := message != nil
			if found != tc.found || err != nil || len(f.seen("thread/items/list")) != tc.reads {
				t.Fatal(found, err, len(f.seen("thread/items/list")))
			}
			if len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
				t.Fatal("a read sent an effect")
			}
		})
	}
}

// A read that failed or was cut short is never "no message".
func TestSourceOnlySteeredThatDidNotReadTheTurnIsAnError(t *testing.T) {
	agent := map[string]any{
		"id":   "item-agent",
		"type": "agentMessage",
		"text": "work",
	}
	cases := map[string]struct {
		method string
		reply  any
		drop   bool
		later  any
	}{
		"membership lost": {method: "thread/read", drop: true},
		"another thread": {
			method: "thread/read",
			reply:  map[string]any{"thread": map[string]any{"id": "thread-other"}},
		},
		"items lost":             {method: "thread/items/list", drop: true},
		"items without rows":     {method: "thread/items/list", reply: map[string]any{"nextCursor": nil}},
		"items without a cursor": {method: "thread/items/list", reply: map[string]any{"data": []any{}}},
		"items of another turn": {
			method: "thread/items/list",
			reply:  openedWith(fixtureRequest{params: map[string]json.RawMessage{"turnId": json.RawMessage(`"turn-other"`)}}, userMessage("op-steer", "")),
		},
		"client ID not a string": {method: "thread/items/list", reply: itemPage(nil, userMessage(7, ""))},
		"a cursor that repeats":  {method: "thread/items/list", reply: itemPage("again", agent)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				switch {
				case q.method == tc.method:
					return tc.reply, tc.drop
				case q.method == "thread/items/list":
					return itemPage(nil, userMessage("op-steer", "more")), false
				}
				return f.response(q)
			}
			message, err := c.FindSteering(context.Background(), clientport.FindSteeringParams{
				Binding:   c.selection.Binding,
				Turn:      completeRef(),
				MessageID: "op-steer",
			})
			found := message != nil
			if found || !errors.Is(err, domain.ErrUnknown) || len(f.seen(tc.method)) == 0 {
				t.Fatal(found, err)
			}
		})
	}
	// The bound read without a failure is all there will ever be of the turn.
	t.Run("longer than the bound", func(t *testing.T) {
		c, f := newLookupFixture(t)
		page := 0
		f.handle = func(q fixtureRequest) (any, bool) {
			if q.method != "thread/items/list" {
				return f.response(q)
			}
			page++
			return itemPage(fmt.Sprint("page-", page), agent), false
		}
		message, err := c.FindSteering(context.Background(), clientport.FindSteeringParams{
			Binding:   c.selection.Binding,
			Turn:      completeRef(),
			MessageID: "op-steer",
		})
		found := message != nil
		if found || err != nil || len(f.seen("thread/items/list")) != evidencePageCount {
			t.Fatal(found, err, len(f.seen("thread/items/list")))
		}
		for _, q := range f.seen("thread/items/list") {
			if string(q.params["limit"]) != strconv.Itoa(evidencePageLimit) {
				t.Fatal("items asked for", string(q.params["limit"]))
			}
		}
	})
}

// Without the message witness nothing is read. A Codex that was measured and
// lacks it keeps no IDs; of one that was not measured that is not known.
func TestSourceOnlySteeredNeedsTheMessageWitness(t *testing.T) {
	for measured, want := range map[bool]error{
		true:  domain.ErrUnsupported,
		false: domain.ErrUnknown,
	} {
		c, f := newFollowupFixture(t)
		c.measured = measured
		message, err := c.FindSteering(context.Background(), clientport.FindSteeringParams{
			Binding:   c.selection.Binding,
			Turn:      completeRef(),
			MessageID: "op-steer",
		})
		found := message != nil
		if found || !errors.Is(err, want) || len(f.requests) != 0 {
			t.Fatal(measured, found, err, len(f.requests))
		}
	}
}

// A page too large for the transport ends the connection, and no look reads past
// it: it is the bound of the search, as it is of Observe.
func TestSourceOnlySteeredTakesAnOversizedPageAsItsBound(t *testing.T) {
	c, f := newLookupFixture(t)
	answer := map[string]any{
		"id":    "item-final",
		"type":  "agentMessage",
		"phase": "final_answer",
		"text":  strings.Repeat("x", websocket.MaxMessageBytes),
	}
	turnItems(f, itemPage("two", userMessage("op-start", "start")), itemPage(nil, answer))
	message, err := c.FindSteering(context.Background(), clientport.FindSteeringParams{
		Binding:   c.selection.Binding,
		Turn:      completeRef(),
		MessageID: "op-steer",
	})
	found := message != nil
	if found || err != nil || len(f.seen("thread/items/list")) != 2 {
		t.Fatal(found, err, len(f.seen("thread/items/list")))
	}
}

// Paging stops while there is time left to check what was read, and a look that
// had a fair window takes that as its bound. One with less says nothing: a later
// look with more time would read further.
func TestSourceOnlySteeredStopsPagingBeforeItsTimeIsOver(t *testing.T) {
	agent := map[string]any{
		"id":   "item-agent",
		"type": "agentMessage",
		"text": "work",
	}
	for name, tc := range map[string]struct {
		window time.Duration
		want   error
	}{
		"a fair window": {window: 6 * time.Second},
		"a short one":   {window: 2 * time.Second, want: domain.ErrUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			page := 0
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method != "thread/items/list" {
					return f.response(q)
				}
				time.Sleep(300 * time.Millisecond)
				page++
				return itemPage(fmt.Sprint("page-", page), agent), false
			}
			ctx, cancel := context.WithTimeout(context.Background(), tc.window)
			defer cancel()
			message, err := c.FindSteering(ctx, clientport.FindSteeringParams{
				Binding:   c.selection.Binding,
				Turn:      completeRef(),
				MessageID: "op-steer",
			})
			found := message != nil
			read := len(f.seen("thread/items/list"))
			if found || !errors.Is(err, tc.want) || read == 0 || read >= evidencePageCount {
				t.Fatal(found, err, read)
			}
		})
	}
}

// turnItems serves the pages of one turn's items, in order, and repeats the last.
func turnItems(f *pipeFixture, pages ...any) {
	served := 0
	f.handle = func(q fixtureRequest) (any, bool) {
		if q.method != "thread/items/list" {
			return f.response(q)
		}
		page := pages[min(served, len(pages)-1)]
		served++
		return page, false
	}
}

func itemPage(next any, items ...map[string]any) any {
	rows := []any{}
	for _, item := range items {
		rows = append(rows, map[string]any{
			"turnId": "turn-exact",
			"item":   item,
		})
	}
	return map[string]any{
		"data":       rows,
		"nextCursor": next,
	}
}
