package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func capturedRecord() Record {
	b := Binding{
		ProfileID:         "profile",
		BackendGeneration: "generation",
		BuildID:           "build",
		HostLifetimeID:    "host",
		ChildLaunchID:     "child",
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
	w := journal.RetirementWrite{
		Scope: journal.Scope{
			ProfileID:         b.ProfileID,
			BackendGeneration: b.BackendGeneration,
		},
		Root:     b.ChatRoot,
		Revision: 1,
		Turns:    []journal.RetirementTurn{},
	}
	p := Publication{
		Binding:       b,
		HandoffID:     "handoff",
		ReceiptDigest: [32]byte{7},
	}
	return Record{
		Version:     1,
		Stage:       Captured,
		Origin:      LiveOwner,
		Publication: p,
		Receipt: journal.RetirementReceipt{
			Write:             w,
			PublicationDigest: p.ReceiptDigest,
		},
	}
}

func TestTransitionRequiresAdjacentStepsAndKnownDigest(t *testing.T) {
	r := capturedRecord()
	ack := CopyRecord(r)
	ack.Stage, ack.ACK = Acknowledged, &ACK{Publication: r.Publication}
	done := CopyRecord(ack)
	zero := 0
	digest := [32]byte{1}
	done.Stage, done.Terminal = Terminated, &Terminal{
		Publication:    r.Publication,
		Kind:           NormalExit,
		StopMode:       GracefulStop,
		ExitCode:       &zero,
		KnownACKDigest: digest,
	}
	for _, tc := range []struct {
		prev   *Record
		next   Record
		digest [32]byte
		want   error
	}{
		{nil, r, [32]byte{}, nil}, {nil, ack, digest, domain.ErrHandoffRefused}, {&r, ack, digest, nil}, {&r, done, digest, domain.ErrHandoffRefused}, {&ack, done, digest, nil}, {&ack, done, [32]byte{2}, domain.ErrHandoffRefused}, {&Record{}, Record{}, digest, domain.ErrHandoffInvalid},
	} {
		if got := tc.next.ValidateTransition(tc.prev, tc.digest); got != tc.want {
			t.Fatalf("transition to %s at %x got %v, want %v", tc.next.Stage, tc.digest, got, tc.want)
		}
	}
}
