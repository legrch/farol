package selection

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestTheServerIsPartOfTheAuthorityAndNotOfAJournalRead(t *testing.T) {
	ctx := context.Background()
	first := codex.ServerIdentity{
		Device: 1,
		Inode:  2,
	}
	s := authoritySnapshot()
	s.Followup, s.Interrupt, s.Message = authorityFollowup(s.Selection), authorityInterrupt(s.Selection), messageQualification(s.Selection)
	s = s.WithServer(first)
	if s.Selection.Server != first || s.Followup.Selection != s.Selection || s.Interrupt.Selection != s.Selection || s.Message.Selection != s.Selection {
		t.Fatal("a witness did not move with the server", s)
	}
	if err := Check(s); err != nil {
		t.Fatal(err)
	}
	for name, now := range map[string]codex.ServerIdentity{
		"gone": {},
		"replaced": {
			Device: 1,
			Inode:  3,
		},
		"made again": {
			Device: 1,
			Inode:  2,
			Made:   1,
		},
	} {
		for _, at := range []int{1, 2} {
			current := s
			physical := &journalCPU{}
			reads := 0
			a, err := NewSelectionAuthority(SelectionAuthorityOptions{
				Selected: s,
				Verifier: physical,
				Now:      func() time.Time { return s.Selection.GrantedAt.Add(time.Minute) },
				ReadCurrent: func(context.Context) (AuthoritySnapshot, error) {
					// The server changes before the first read or between the two.
					if reads++; reads == at {
						current = current.WithServer(now)
					}
					return current, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := a.RecheckJournal(ctx, s.Selection.Binding); err != nil || reads != 2 || physical.journal != 1 {
				t.Fatal(name, at, "stored work was withheld", err, reads)
			}
			current, reads = s, 0
			if err := a.Recheck(ctx, s.Selection.Binding); !errors.Is(err, domain.ErrIdentity) {
				t.Fatal(name, at, "an effect passed over another server", err)
			}
			// Nothing but the server is waived.
			current, reads = s, 0
			current.ComputerGeneration++
			current.GrantComputerGeneration, current.VerifiedComputerGeneration = current.ComputerGeneration, current.ComputerGeneration
			if err := a.RecheckJournal(ctx, s.Selection.Binding); !errors.Is(err, domain.ErrIdentity) {
				t.Fatal(name, at, "another publication was read", err)
			}
		}
	}
}

type journalCPU struct {
	journal int
}

func (*journalCPU) Verify(context.Context, Selection) error { return nil }

func (j *journalCPU) VerifyJournal(context.Context, Selection) error {
	j.journal++
	return nil
}
