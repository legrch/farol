package lease

import "testing"

func TestLiveness(t *testing.T) {
	child := Child{PID: 6000, StartedAt: at(1000)}
	for name, row := range map[string]struct {
		child    Child
		seen     Seen
		sameZone bool
		want     Liveness
	}{
		"a failed look":              {child, Seen{}, true, Unknown},
		"no such process":            {child, Seen{Known: true}, false, Ended},
		"no start, no such process":  {Child{PID: 6000}, Seen{Known: true}, true, Ended},
		"no recorded start":          {Child{PID: 6000}, Seen{Known: true, Present: true, StartedAt: at(1000)}, true, Unknown},
		"no start now":               {child, Seen{Known: true, Present: true}, true, Unknown},
		"the same start":             {child, Seen{Known: true, Present: true, StartedAt: at(1000)}, false, Live},
		"a later start":              {child, Seen{Known: true, Present: true, StartedAt: at(2000)}, true, Ended},
		"a later start, other zone":  {child, Seen{Known: true, Present: true, StartedAt: at(2000)}, false, Unknown},
		"later by a quarter hour":    {child, Seen{Known: true, Present: true, StartedAt: at(1000 + zoneStep)}, true, Unknown},
		"later by every zone":        {child, Seen{Known: true, Present: true, StartedAt: at(1000 + zoneSpan)}, true, Unknown},
		"later than any zone":        {child, Seen{Known: true, Present: true, StartedAt: at(1000 + zoneSpan + zoneStep)}, true, Ended},
		"a start before the process": {child, Seen{Known: true, Present: true, StartedAt: at(500)}, true, Unknown},
	} {
		if got := row.child.Liveness(row.seen, row.sameZone); got != row.want {
			t.Errorf("%s = %d, want %d", name, got, row.want)
		}
	}
}

func TestAProcessBeganAfterAFileInEveryZone(t *testing.T) {
	for name, row := range map[string]struct {
		seen Seen
		want bool
	}{
		"a failed look":       {Seen{Present: true, StartedAt: at(1000 + 2*zoneSpan)}, false},
		"no such process":     {Seen{Known: true, StartedAt: at(1000 + 2*zoneSpan)}, false},
		"no start":            {Seen{Known: true, Present: true}, false},
		"before it":           {Seen{Known: true, Present: true, StartedAt: at(500)}, false},
		"later by every zone": {Seen{Known: true, Present: true, StartedAt: at(1000 + zoneSpan)}, false},
		"later than any zone": {Seen{Known: true, Present: true, StartedAt: at(1001 + zoneSpan)}, true},
	} {
		if got := row.seen.StartedAfter(1000); got != row.want {
			t.Errorf("%s = %v", name, got)
		}
	}
}

func TestJudgeLetsGoOnlyWhatHasEnded(t *testing.T) {
	for _, step := range []Step{Announced, Listed} {
		for _, owner := range []Liveness{Unknown, Live, Ended} {
			for _, child := range []Liveness{Unknown, Live, Ended} {
				l := listed()
				l.Step = step
				got := l.Judge(func(c Child) Liveness {
					if c.PID == l.OwnerPID {
						return owner
					}
					return child
				})
				if (got == None) != (step == Listed && owner == Ended && child == Ended) {
					t.Errorf("%s, owner %d, child %d: %q", step, owner, child, got)
				}
			}
		}
	}
}

func TestJudgeLegacy(t *testing.T) {
	const now = 10 * legacyAge
	if JudgeLegacy(now-legacyAge, now, false) != TooRecent || JudgeLegacy(now-legacyAge-1, now, true) != Shielded || JudgeLegacy(now-legacyAge-1, now, false) != None {
		t.Fatal("an extraction without a lease is judged otherwise")
	}
}
