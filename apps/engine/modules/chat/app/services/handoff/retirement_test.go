package handoff

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// retirementCells is the lifetime a Retirement runs in.
type retirementCells struct {
	gate     trackingGate
	freezes  int
	releases int
	freeze   error
	release  error
}

func (c *retirementCells) retirement(t *testing.T, owner *Service) *Retirement {
	t.Helper()
	var retirement *Retirement
	retirement = NewRetirement(RetirementDependencies{Gate: &c.gate, Owner: owner, Binding: binding(),
		Freeze: func(context.Context) (repo.CleanRetirement, error) {
			c.freezes++
			if !retirement.attempted || !c.gate.inside {
				t.Fatal("froze before the claim or outside the gate")
			}
			if c.freeze != nil {
				return nil, c.freeze
			}
			return &fixtureOrigin{receipt: receipt(binding())}, nil
		},
		Release: func() error {
			c.releases++
			if !c.gate.inside {
				t.Fatal("released outside the gate")
			}
			return c.release
		},
	})
	return retirement
}

func TestRetirementPreparesOnceAndKeepsItsPublication(t *testing.T) {
	m := &memoryStore{}
	s, _ := New(m)
	cells := &retirementCells{}
	r := cells.retirement(t, s)
	out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"})
	if err != nil || out.Publication.HandoffID != "handoff-1" || out.Publication.Binding != binding() || r.publication == nil || *r.publication != out.Publication {
		t.Fatal("prepare", out, err)
	}
	if out, err = r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-2"}); out != nil || err != Refused {
		t.Fatal("second prepare", out, err)
	}
	if cells.freezes != 1 || m.calls != 1 || cells.gate.inside {
		t.Fatal("prepare repeated or kept the gate", cells.freezes, m.calls)
	}
}

// A copy taken before the attempt shares its claim and its publication.
func TestRetirementIsSpentForACopyTakenBeforeIt(t *testing.T) {
	s, _ := New(&memoryStore{})
	cells := &retirementCells{freeze: errors.New("freeze unconfirmed")}
	r := cells.retirement(t, s)
	held := *r
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != cells.freeze {
		t.Fatal("prepare", out, err)
	}
	if out, err := held.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != Refused || cells.freezes != 1 {
		t.Fatal("a copy froze again", out, err, cells.freezes)
	}
}

func TestRetirementPrepareKeepsTheFirstFailureAndStaysClaimed(t *testing.T) {
	for name, c := range map[string]struct {
		freeze error
		fault  string
		want   error
		calls  int
	}{
		"freeze":      {freeze: errors.New("unsettled owner")},
		"publication": {fault: "error", want: Unknown, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			m := &memoryStore{fault: c.fault}
			s, _ := New(m)
			cells := &retirementCells{freeze: c.freeze}
			want := c.want
			if want == nil {
				want = c.freeze
			}
			r := cells.retirement(t, s)
			if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != want {
				t.Fatal("first failure", out, err)
			}
			if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != Refused {
				t.Fatal("claim released", out, err)
			}
			if ack, err := r.Acknowledge(context.Background(), RetirementAcknowledgeCommand{HandoffID: "handoff-1", ReceiptDigest: strings.Repeat("ab", 32)}); ack != nil || err != Refused || cells.releases != 0 {
				t.Fatal("ACK after a failed prepare", ack, err)
			}
			if r.publication != nil || cells.freezes != 1 || m.calls != c.calls {
				t.Fatal("failed prepare published or repeated", cells.freezes, m.calls)
			}
		})
	}
}

func TestRetirementAcknowledgesOnlyItsOwnPublication(t *testing.T) {
	m := &memoryStore{}
	s, _ := New(m)
	cells := &retirementCells{}
	r := cells.retirement(t, s)
	exact := RetirementAcknowledgeCommand{HandoffID: "handoff-1", ReceiptDigest: hex.EncodeToString(append([]byte{7}, make([]byte, 31)...))}
	if out, err := r.Acknowledge(context.Background(), exact); out != nil || err != Refused {
		t.Fatal("ACK before prepare", out, err)
	}
	if _, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); err != nil {
		t.Fatal(err)
	}
	for name, cmd := range map[string]RetirementAcknowledgeCommand{
		"crossed-handoff": {HandoffID: "handoff-2", ReceiptDigest: exact.ReceiptDigest},
		"crossed-digest":  {HandoffID: "handoff-1", ReceiptDigest: strings.Repeat("ab", 32)},
		"zero-digest":     {HandoffID: "handoff-1", ReceiptDigest: strings.Repeat("0", 64)},
		"short-digest":    {HandoffID: "handoff-1", ReceiptDigest: "07"},
	} {
		if out, err := r.Acknowledge(context.Background(), cmd); out != nil || err != Refused {
			t.Fatal(name, out, err)
		}
	}
	if cells.releases != 0 || m.calls != 1 {
		t.Fatal("a refused ACK acted", cells.releases, m.calls)
	}
	cells.release = errors.New("reader close unknown")
	if out, err := r.Acknowledge(context.Background(), exact); out != nil || err != cells.release || m.calls != 1 {
		t.Fatal("ACK over an unreleased reader", out, err, m.calls)
	}
	cells.release = nil
	out, err := r.Acknowledge(context.Background(), exact)
	if err != nil || out.Digest != m.head.Digest || m.head.Record.Stage != handoff.Acknowledged || m.calls != 2 || cells.gate.inside {
		t.Fatal("ACK", out, err, m.calls)
	}
	if out, err = r.Acknowledge(context.Background(), exact); out != nil || err != Refused || m.calls != 2 {
		t.Fatal("ACK replay", out, err, m.calls)
	}
}

func TestRetirementRefusesAnUnpublishableHandoffBeforeTheClaim(t *testing.T) {
	m := &memoryStore{}
	s, _ := New(m)
	cells := &retirementCells{}
	r := cells.retirement(t, s)
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: strings.Repeat("h", 121)}); out != nil || err != Invalid || r.attempted || cells.freezes != 0 || m.calls != 0 {
		t.Fatal("an oversized handoff cost the attempt", out, err, r.attempted, cells.freezes)
	}
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: strings.Repeat("h", 120)}); err != nil || out == nil || cells.freezes != 1 {
		t.Fatal("longest handoff", out, err)
	}
}
