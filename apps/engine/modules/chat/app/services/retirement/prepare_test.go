package retirement

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestRetirementPreparesOnceAndKeepsItsPublication(t *testing.T) {
	m := &recordingPublisher{}
	cells := &retirementCells{}
	r := cells.retirement(t, m)
	out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"})
	if err != nil || out.Publication.HandoffID != "handoff-1" || out.Publication.Binding != binding() || r.publication == nil || *r.publication != out.Publication {
		t.Fatal("prepare", out, err)
	}
	if out, err = r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-2"}); out != nil || err != domain.ErrHandoffRefused {
		t.Fatal("second prepare", out, err)
	}
	if cells.freezes != 1 || m.calls != 1 || cells.gate.inside {
		t.Fatal("prepare repeated or kept the gate", cells.freezes, m.calls)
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
		"publication": {fail: domain.ErrHandoffUnknown, want: domain.ErrHandoffUnknown, calls: 1},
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
			if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: "handoff-1"}); out != nil || err != domain.ErrHandoffRefused {
				t.Fatal("claim released", out, err)
			}
			if ack, err := r.Acknowledge(context.Background(), AcknowledgeCommand{
				HandoffID:     "handoff-1",
				ReceiptDigest: strings.Repeat("ab", 32),
			}); ack != nil || err != domain.ErrHandoffRefused || cells.releases != 0 {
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
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: strings.Repeat("h", 121)}); out != nil || err != domain.ErrHandoffInvalid || r.attempted || cells.freezes != 0 || m.calls != 0 {
		t.Fatal("an oversized handoff cost the attempt", out, err, r.attempted, cells.freezes)
	}
	if out, err := r.Prepare(context.Background(), PrepareCommand{HandoffID: strings.Repeat("h", 120)}); err != nil || out == nil || cells.freezes != 1 {
		t.Fatal("longest handoff", out, err)
	}
}

func binding() handoff.Binding {
	return handoff.Binding{
		ProfileID:         "profile",
		BackendGeneration: "generation-1",
		BuildID:           "build",
		HostLifetimeID:    "host-1",
		ChildLaunchID:     "child-1",
		ParentRoot: journal.Root{
			Device:   1,
			Inode:    2,
			OwnerUID: 501,
		},
		ChatRoot: journal.Root{
			Device:   1,
			Inode:    3,
			OwnerUID: 501,
		},
	}
}

func receipt(b handoff.Binding) journal.RetirementReceipt {
	return journal.RetirementReceipt{
		Write: journal.RetirementWrite{
			Scope: journal.Scope{
				ProfileID:         b.ProfileID,
				BackendGeneration: b.BackendGeneration,
			},
			Root:             b.ChatRoot,
			PreviousRevision: 0,
			Revision:         1,
			Turns:            []journal.RetirementTurn{},
		},
		PublicationDigest: [32]byte{7},
	}
}
