package session

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type gate struct {
	locked bool
}

func (g *gate) Lock()   { g.locked = true }
func (g *gate) Unlock() { g.locked = false }

// lifetime records the order of one close; claims fail at the listed checks.
type lifetime struct {
	gate   gate
	built  *Service
	steps  []string
	lost   int
	drain  error
	checks int
}

func (l *lifetime) Verify() error {
	l.checks++
	l.record("verify")
	if l.checks == l.lost {
		return errors.New("claim lost")
	}
	return nil
}

func (l *lifetime) record(step string) {
	if !l.built.attempted || !l.gate.locked {
		step += " unclaimed"
	}
	l.steps = append(l.steps, step)
}

// service is the one service of this lifetime, as composition builds it.
func (l *lifetime) service() *Service {
	if l.built == nil {
		l.built = New(Deps{
			Gate:  &l.gate,
			Claim: l,
			Drain: func(context.Context) error {
				l.record("drain")
				return l.drain
			},
		})
	}
	return l.built
}

func TestCloseDrainsBetweenTwoClaimChecksOnce(t *testing.T) {
	l := &lifetime{}
	if out, err := l.service().Close(context.Background(), CloseCommand{Malformed: true}); out != nil || err != Refused || l.service().attempted || l.steps != nil {
		t.Fatal("malformed close claimed or acted", out, err, l.steps)
	}
	if out, err := l.service().Close(context.Background(), CloseCommand{}); out == nil || err != nil {
		t.Fatal("close", out, err)
	}
	if !slices.Equal(l.steps, []string{"verify", "drain", "verify"}) {
		t.Fatal("order", l.steps)
	}
	if out, err := l.service().Close(context.Background(), CloseCommand{}); out != nil || err != Refused || len(l.steps) != 3 || l.gate.locked {
		t.Fatal("second close", out, err, l.steps)
	}
}

func TestCloseStaysClaimedWhenTheDrainIsUnconfirmed(t *testing.T) {
	for name, c := range map[string]struct {
		lost  int
		drain error
		steps []string
	}{
		"claim-before": {lost: 1, steps: []string{"verify"}},
		"drain":        {drain: errors.New("unsettled"), steps: []string{"verify", "drain"}},
		"claim-after":  {lost: 2, steps: []string{"verify", "drain", "verify"}},
	} {
		t.Run(name, func(t *testing.T) {
			l := &lifetime{
				lost:  c.lost,
				drain: c.drain,
			}
			s := l.service()
			if out, err := s.Close(context.Background(), CloseCommand{}); out != nil || err != Unconfirmed {
				t.Fatal("unconfirmed drain", out, err)
			}
			if out, err := s.Close(context.Background(), CloseCommand{}); out != nil || err != Refused {
				t.Fatal("claim released", out, err)
			}
			if !slices.Equal(l.steps, c.steps) {
				t.Fatal("steps", l.steps)
			}
		})
	}
}

// A copy taken before the attempt shares its claim.
func TestCloseIsSpentForACopyTakenBeforeIt(t *testing.T) {
	l := &lifetime{drain: errors.New("drain unconfirmed")}
	held := *l.service()
	if out, err := l.service().Close(context.Background(), CloseCommand{}); out != nil || err != Unconfirmed {
		t.Fatal("close", out, err)
	}
	before := len(l.steps)
	if out, err := held.Close(context.Background(), CloseCommand{}); out != nil || err != Refused || len(l.steps) != before {
		t.Fatal("a copy drained again", out, err, l.steps)
	}
}

func TestCodesKeepTheirWireText(t *testing.T) {
	if Refused.Error() != "FRESH_SESSION_CLOSE_REFUSED" || Unconfirmed.Error() != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal(Refused, Unconfirmed)
	}
}
