package lifecycle

import (
	"context"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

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
	if _, err := followOn(s, context.Background(), c, followInput()); err != domain.ErrLifecycleUnsettled {
		t.Fatal("socket delivery released")
	}
}

func TestBackpressureIsBoundedAndFrameACKAllowsContiguousReconnect(t *testing.T) {
	for _, ack := range []bool{false, true} {
		t.Run(fmt.Sprint(ack), func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			c.handle.frames, _ = stream.New(stream.ScopeOf(c.handle.fixed), stream.Limits{
				Frames:     4,
				FrameBytes: 1024,
				Bytes:      4096,
			})
			block := browser.Observation{
				Kind:       browser.AnswerDelta,
				UserTurnID: "user-1",
				ReplyID:    "reply-1",
				SegmentID:  "block",
				Text:       "one",
			}
			second := block
			second.SegmentID = "second"
			second.Text = "two"
			b.events = []browser.Observation{{Kind: browser.Accepted, UserTurnID: "user-1"}, block, second}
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
				if err != domain.ErrLifecycleUnsettled || j.count() != writes || c.handle.output.Text() != "one" {
					t.Fatal("overflow published partial state")
				}
				return
			}
			if err != nil || c.handle.output.Text() != "onetwo" {
				t.Fatalf("drained result=%v", err)
			}
			if _, err := c.Events(context.Background(), 0); err != domain.ErrStreamGap {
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
