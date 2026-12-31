package lifecycle

import (
	"context"
	"strings"
	"testing"

	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
)

func TestSemanticRedrawEqualBlocksAndChangedCommittedBlock(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "same")
	first := b.events[1]
	other := first
	other.SegmentID = "second"
	changed := first
	changed.Text = "changed"
	b.events = []domainbrowser.Observation{b.events[0], first, first, other, changed}
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	frames, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	deltas := 0
	for _, frame := range frames {
		if strings.Contains(string(frame.Data), "response.output_text.delta") {
			deltas++
		}
	}
	if deltas != 2 || c.handle.output.Text() != "samesame" {
		t.Fatal("text identity dedup lost repeated paragraph")
	}
	if err := c.Observe(context.Background(), 100); err != domainlifecycle.Unsettled {
		t.Fatal("mutated committed output published")
	}
	if len(b.sent) != 1 {
		t.Fatal("mutation resent")
	}
}
