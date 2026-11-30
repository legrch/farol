package mutation

import (
	"testing"
	"time"
)

var clockOrigin = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
var clockBorn = clockOrigin.Add(-200 * 24 * time.Hour)

func clockStart(t *testing.T, prev *retentionClock, wall time.Time) (*retentionClock, retentionTrust) {
	t.Helper()
	next, trust := advanceRetentionClock(prev, wall, clockBorn)
	if !next.valid() {
		t.Fatalf("invalid state written: %+v", next)
	}
	return &next, trust
}

func TestRetentionClockNeedsTwoStartsADayApart(t *testing.T) {
	state, trust := clockStart(t, nil, clockOrigin)
	if trust.gate != retentionFirst || !trust.now.Equal(clockOrigin) {
		t.Fatalf("the first start pruned: %+v", trust)
	}
	state, trust = clockStart(t, state, clockOrigin.Add(23*time.Hour))
	if trust.gate != retentionFirst || trust.now.Sub(clockOrigin) != 23*time.Hour {
		t.Fatalf("23 h after the first start pruned: %+v", trust)
	}
	state, trust = clockStart(t, state, clockOrigin.Add(24*time.Hour))
	if trust.gate != retentionOpen || trust.now.Sub(clockOrigin) != 24*time.Hour {
		t.Fatalf("24 h after the first start still closed: %+v", trust)
	}
	if _, trust = clockStart(t, state, clockOrigin.Add(25*time.Hour)); trust.gate != retentionOpen {
		t.Fatal("the gate closed again")
	}
}

func TestRetentionClockForwardJumpMovesTrustedTimeOneDay(t *testing.T) {
	for _, days := range []int{7, 40, 4000} {
		state, _ := clockStart(t, nil, clockOrigin)
		state, _ = clockStart(t, state, clockOrigin.Add(24*time.Hour))
		jumped := clockOrigin.Add(24*time.Hour + time.Duration(days)*24*time.Hour)
		next, trust := clockStart(t, state, jumped)
		if got := trust.now.Sub(state.Trusted); got != 24*time.Hour || !next.Wall.Equal(jumped) {
			t.Fatalf("a %d day jump moved trusted time by %v", days, got)
		}
		// Ages catch up by a day per start, never faster.
		for n := 1; n <= 3; n++ {
			previous := next.Trusted
			next, trust = clockStart(t, next, jumped.Add(time.Duration(n)*7*24*time.Hour))
			if trust.now.Sub(previous) != 24*time.Hour {
				t.Fatalf("catch-up start %d moved by %v", n, trust.now.Sub(previous))
			}
		}
	}
}

func TestRetentionClockSmallGapsAdvanceByTheRealGap(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	_, trust := clockStart(t, state, clockOrigin.Add(90*time.Minute))
	if trust.now.Sub(clockOrigin) != 90*time.Minute {
		t.Fatalf("real elapsed time was not followed: %v", trust.now)
	}
}

func TestRetentionClockBehindWallSkipsAndKeepsTrustedTime(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	state, _ = clockStart(t, state, clockOrigin.Add(48*time.Hour))
	behind := clockOrigin.Add(10 * time.Hour)
	next, trust := clockStart(t, state, behind)
	if trust.gate != retentionBehind || !trust.now.Equal(state.Trusted) || !next.Trusted.Equal(state.Trusted) || !next.First.Equal(state.First) {
		t.Fatalf("a clock behind changed trusted time or pruned: %+v %+v", next, trust)
	}
	if !next.Wall.Equal(behind) {
		t.Fatal("the wall clock seen was not recorded")
	}
	// The next honest start works from the value just recorded.
	_, trust = clockStart(t, next, behind.Add(6*time.Hour))
	if trust.gate != retentionOpen || trust.now.Sub(state.Trusted) != 6*time.Hour {
		t.Fatalf("recovery after a clock behind: %+v", trust)
	}
}

func TestRetentionClockRestartsFromTheWallClockWhenUnreadable(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	state, _ = clockStart(t, state, clockOrigin.Add(5*24*time.Hour))
	for name, prev := range map[string]*retentionClock{
		"missing":     nil,
		"zero":        {},
		"first-later": {Wall: state.Wall, Trusted: state.Trusted, First: state.Trusted.Add(time.Hour)},
		"no-first":    {Wall: state.Wall, Trusted: state.Trusted},
	} {
		wall := clockOrigin.Add(90 * 24 * time.Hour)
		next, trust := advanceRetentionClock(prev, wall, clockBorn)
		if trust.gate != retentionFirst || !next.Trusted.Equal(wall) || !next.First.Equal(wall) || !trust.now.Equal(wall) {
			t.Fatalf("%s: the two-start rule did not restart: %+v %+v", name, next, trust)
		}
	}
}

func TestRetentionClockUnknownBirthSkipsAgePruning(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	next, trust := advanceRetentionClock(state, clockOrigin.Add(20*time.Hour), time.Time{})
	if trust.gate != retentionBirth || next.Trusted.Sub(state.Trusted) != 20*time.Hour {
		t.Fatalf("unknown birth did not close the gate: %+v", trust)
	}
}

func TestRetentionTrustClampsImpossibleMtimes(t *testing.T) {
	trust := retentionTrust{now: clockOrigin, born: clockOrigin.Add(-100 * 24 * time.Hour)}
	for name, tc := range map[string]struct {
		mtime time.Time
		age   time.Duration
	}{
		"real":             {clockOrigin.Add(-8 * 24 * time.Hour), 8 * 24 * time.Hour},
		"born":             {trust.born, 100 * 24 * time.Hour},
		"before-born":      {trust.born.Add(-time.Nanosecond), 0},
		"ancient":          {time.Unix(0, 0), 0},
		"zero":             {time.Time{}, 0},
		"now":              {clockOrigin, 0},
		"within-allowance": {clockOrigin.Add(5 * time.Minute), 0},
		"future":           {clockOrigin.Add(5*time.Minute + time.Nanosecond), 0},
		"far-future":       {clockOrigin.Add(400 * 24 * time.Hour), 0},
	} {
		if got := trust.age(tc.mtime); got != tc.age {
			t.Fatalf("%s: age %v, want %v", name, got, tc.age)
		}
	}
}

func TestRetentionClockBytesAreCanonicalAndStrict(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	state, _ = clockStart(t, state, clockOrigin.Add(26*time.Hour))
	raw, err := encodeRetentionClock(*state)
	if err != nil || raw[len(raw)-1] != '\n' {
		t.Fatalf("encode: %q %v", raw, err)
	}
	got := decodeRetentionClock(raw)
	if got == nil || !got.Wall.Equal(state.Wall) || !got.Trusted.Equal(state.Trusted) || !got.First.Equal(state.First) {
		t.Fatalf("roundtrip lost state: %+v", got)
	}
	for name, bad := range map[string][]byte{
		"empty":       nil,
		"garbage":     []byte("{"),
		"no-newline":  raw[:len(raw)-1],
		"trailing":    append(append([]byte{}, raw...), ' '),
		"unknown":     []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"2026-12-01T09:00:00Z","x":1}` + "\n"),
		"missing":     []byte(`{"wall":"2026-12-01T09:00:00Z"}` + "\n"),
		"zero-first":  []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"0001-01-01T00:00:00Z"}` + "\n"),
		"not-a-time":  []byte(`{"wall":"x","trusted":"x","first":"x"}` + "\n"),
		"first-later": []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"2026-12-02T09:00:00Z"}` + "\n"),
	} {
		if decodeRetentionClock(bad) != nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}
