package handoff

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestRetirementPreparesOnceAndKeepsItsPublication(t *testing.T) {
	m := &recordingPublisher{}
	cells := &retirementCells{}
	r := cells.retirement(t, m)
	out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"})
	if err != nil || out.Publication.HandoffID != "handoff-1" || out.Publication.Binding != binding() || r.publication == nil || *r.publication != out.Publication {
		t.Fatal("prepare", out, err)
	}
	if out, err = r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-2"}); out != nil || err != handoff.Refused {
		t.Fatal("second prepare", out, err)
	}
	if cells.freezes != 1 || m.calls != 1 || cells.gate.inside {
		t.Fatal("prepare repeated or kept the gate", cells.freezes, m.calls)
	}
}

// A copy taken before the attempt shares its claim and its publication.
func TestRetirementIsSpentForACopyTakenBeforeIt(t *testing.T) {
	cells := &retirementCells{freeze: errors.New("freeze unconfirmed")}
	r := cells.retirement(t, &recordingPublisher{})
	held := *r
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != cells.freeze {
		t.Fatal("prepare", out, err)
	}
	if out, err := held.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != handoff.Refused || cells.freezes != 1 {
		t.Fatal("a copy froze again", out, err, cells.freezes)
	}
}

func TestRetirementPrepareKeepsTheFirstFailureAndStaysClaimed(t *testing.T) {
	for name, c := range map[string]struct {
		freeze error
		fail   error
		want   error
		calls  int
	}{
		"freeze":      {freeze: errors.New("unsettled owner")},
		"publication": {fail: handoff.Unknown, want: handoff.Unknown, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			m := &recordingPublisher{fail: c.fail}
			cells := &retirementCells{freeze: c.freeze}
			want := c.want
			if want == nil {
				want = c.freeze
			}
			r := cells.retirement(t, m)
			if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != want {
				t.Fatal("first failure", out, err)
			}
			if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != handoff.Refused {
				t.Fatal("claim released", out, err)
			}
			if ack, err := r.Acknowledge(context.Background(), RetirementAcknowledgeCommand{HandoffID: "handoff-1", ReceiptDigest: strings.Repeat("ab", 32)}); ack != nil || err != handoff.Refused || cells.releases != 0 {
				t.Fatal("ACK after a failed prepare", ack, err)
			}
			if r.publication != nil || cells.freezes != 1 || m.calls != c.calls {
				t.Fatal("failed prepare published or repeated", cells.freezes, m.calls)
			}
		})
	}
}

func TestRetirementRefusesAnUnpublishableHandoffBeforeTheClaim(t *testing.T) {
	m := &recordingPublisher{}
	cells := &retirementCells{}
	r := cells.retirement(t, m)
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: strings.Repeat("h", 121)}); out != nil || err != handoff.Invalid || r.attempted || cells.freezes != 0 || m.calls != 0 {
		t.Fatal("an oversized handoff cost the attempt", out, err, r.attempted, cells.freezes)
	}
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: strings.Repeat("h", 120)}); err != nil || out == nil || cells.freezes != 1 {
		t.Fatal("longest handoff", out, err)
	}
}
