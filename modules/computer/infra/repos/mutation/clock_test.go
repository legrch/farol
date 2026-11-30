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
		t.Fatalf("realTime elapsed time was not followed: %v", trust.now)
	}
}

func TestRetentionClockBehindWallCreditsNothingAndKeepsTheHighWaterMark(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	state, _ = clockStart(t, state, clockOrigin.Add(48*time.Hour))
	mark := state.Wall
	behind := clockOrigin.Add(10 * time.Hour)
	next, trust := clockStart(t, state, behind)
	if trust.gate != retentionBehind || !next.Wall.Equal(mark) {
		t.Fatalf("a clock behind lowered the mark or pruned: %+v %+v", next, trust)
	}
	if !next.Trusted.Equal(behind) || next.First.After(next.Trusted) || !trust.now.Equal(behind) {
		t.Fatalf("trusted time stayed above the wall clock: %+v", next)
	}
	// Every start below the mark stays closed and credits nothing.
	for _, wall := range []time.Duration{11 * time.Hour, 40 * time.Hour, 47 * time.Hour} {
		var tr retentionTrust
		next, tr = clockStart(t, next, clockOrigin.Add(wall))
		if tr.gate != retentionBehind || !next.Trusted.Equal(behind) || !next.Wall.Equal(mark) {
			t.Fatalf("below the mark at +%v: %+v %+v", wall, next, tr)
		}
	}
	// Equality with the mark never reopens the gate and credits nothing.
	next, trust = clockStart(t, next, mark)
	if trust.gate != retentionBehind || !next.Trusted.Equal(behind) || next.Open || !next.First.Equal(next.Trusted) {
		t.Fatalf("a wall clock equal to the mark reopened the gate: %+v %+v", next, trust)
	}
	// Only the part above the mark counts, and two starts a day apart come first.
	next, trust = clockStart(t, next, mark.Add(6*time.Hour))
	if trust.gate != retentionFirst || next.Trusted.Sub(behind) != 6*time.Hour || !next.Wall.Equal(mark.Add(6*time.Hour)) {
		t.Fatalf("recovery credited more than the part above the mark: %+v %+v", next, trust)
	}
}

// The review sequences: after the rollback no later start up to and including
// the one that returns to the mark may open the gate.
func TestRetentionClockReturnToTheMarkNeverOpensTheGate(t *testing.T) {
	h := func(hours int) time.Duration { return time.Duration(hours) * time.Hour }
	for name, tc := range map[string]struct {
		walls    []time.Duration
		rollback int // index of the first start below the mark
	}{
		"T, T+30d, T+20d, T+30d":          {[]time.Duration{0, h(720), h(480), h(720)}, 2},
		"T, T+48h, T+25h, T+48h":          {[]time.Duration{0, h(48), h(25), h(48)}, 2},
		"T, T+24h, T+48h, T+36h, T+48h":   {[]time.Duration{0, h(24), h(48), h(36), h(48)}, 3},
		"rollback then repeated equality": {[]time.Duration{0, h(48), h(25), h(48), h(48), h(48)}, 2},
	} {
		var state *retentionClock
		for n, wall := range tc.walls {
			var trust retentionTrust
			state, trust = clockStart(t, state, clockOrigin.Add(wall))
			if n >= tc.rollback && trust.gate == retentionOpen {
				t.Fatalf("%s: the gate opened at start %d", name, n)
			}
			if n >= tc.rollback && state.Open {
				t.Fatalf("%s: start %d cleared the rollback without passing the mark", name, n)
			}
			if n >= tc.rollback && !state.First.Equal(state.Trusted) {
				t.Fatalf("%s: start %d did not restart the two-start wait", name, n)
			}
		}
		// Above the mark the state reopens but the two-start wait still applies.
		var trust retentionTrust
		state, trust = clockStart(t, state, state.Wall.Add(time.Hour))
		if !state.Open || trust.gate != retentionFirst {
			t.Fatalf("%s: passing the mark: %+v %+v", name, state, trust)
		}
		state, trust = clockStart(t, state, state.Wall.Add(24*time.Hour))
		if trust.gate != retentionOpen {
			t.Fatalf("%s: a day later the gate is still closed: %+v", name, trust)
		}
	}
}

func TestRetentionClockRollbackSequencesNeverOpenTheGate(t *testing.T) {
	// T, T+23h, T, T+1h: the clock shows 24 h of progress, none of it new.
	state, trust := clockStart(t, nil, clockOrigin)
	for _, wall := range []time.Duration{23 * time.Hour, 0, time.Hour} {
		state, trust = clockStart(t, state, clockOrigin.Add(wall))
		if trust.gate == retentionOpen {
			t.Fatalf("the gate opened at +%v", wall)
		}
	}
	// Alternating T and T+24h credits one day once and then nothing.
	state, trust = clockStart(t, nil, clockOrigin)
	for n := 1; n <= 100; n++ {
		wall := clockOrigin
		if n%2 == 1 {
			wall = clockOrigin.Add(24 * time.Hour)
		}
		state, trust = clockStart(t, state, wall)
		if state.Trusted.Before(clockOrigin) || state.Trusted.After(clockOrigin.Add(24*time.Hour)) {
			t.Fatalf("start %d: trusted time left [T, T+24h]: %v", n, state.Trusted.Sub(clockOrigin))
		}
		if n >= 2 && trust.gate == retentionOpen {
			t.Fatalf("start %d: the gate opened again", n)
		}
	}
}

// After a rollback, a record written under any clock must never look older than
// the realTime time since it was written, beyond the one day a single start may
// credit. The test keeps the realTime timeline apart from the wall clock.
func TestRetentionClockRollbackDoesNotAgeNewRecords(t *testing.T) {
	realTime := func(hours int) time.Time { return clockOrigin.Add(time.Duration(hours) * time.Hour) }
	state, trust := clockStart(t, nil, realTime(0))
	for n := 1; n <= 30; n++ {
		state, trust = clockStart(t, state, realTime(24*n))
	}
	if trust.gate != retentionOpen {
		t.Fatal("setup: the honest profile never opened")
	}
	type written struct{ mtime, at time.Time }
	var records []written
	// The wall clock is set 40 days back for three starts, an hour apart; each
	// start writes a record stamped with that wall clock.
	for n := 1; n <= 3; n++ {
		at, wall := realTime(24*30+n), realTime(24*30+n).Add(-40*24*time.Hour)
		state, trust = clockStart(t, state, wall)
		if trust.gate == retentionOpen {
			t.Fatal("the gate was open under a clock 40 days behind")
		}
		records = append(records, written{mtime: wall, at: at})
	}
	// The clock is corrected a day later; daily starts follow, each writing too.
	for n := 0; n < 15; n++ {
		at := realTime(24*31 + 24*n)
		state, trust = clockStart(t, state, at)
		for _, r := range records {
			if age := trust.age(r.mtime); age > at.Sub(r.at)+retentionStep {
				t.Fatalf("start %d: a record written %v ago looks %v old", n, at.Sub(r.at), age)
			}
		}
		if trust.gate == retentionOpen {
			store := []retentionMember{{key: "a", size: 1, mtime: records[0].mtime}, {key: "b", size: 1, mtime: records[2].mtime, protected: true}}
			if plan := mustPlan(t, eager(), trust, store); at.Sub(records[0].at) < 6*24*time.Hour && plan.prunable != 0 {
				t.Fatalf("start %d: records written %v ago became eligible", n, at.Sub(records[0].at))
			}
		}
		records = append(records, written{mtime: at, at: at})
	}
}

func TestRetentionClockRestartsFromTheWallClockWhenUnreadable(t *testing.T) {
	state, _ := clockStart(t, nil, clockOrigin)
	state, _ = clockStart(t, state, clockOrigin.Add(5*24*time.Hour))
	for name, prev := range map[string]*retentionClock{
		"missing":              nil,
		"zero":                 {},
		"first-later":          {Wall: state.Wall, Trusted: state.Trusted, First: state.Trusted.Add(time.Hour), Open: true},
		"closed-first-earlier": {Wall: state.Wall, Trusted: state.Trusted, First: state.Trusted.Add(-time.Hour)},
		"trusted-above-wall":   {Wall: state.Wall, Trusted: state.Wall.Add(time.Hour), First: state.First, Open: true},
		"no-first":             {Wall: state.Wall, Trusted: state.Trusted, Open: true},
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
		"realTime":         {clockOrigin.Add(-8 * 24 * time.Hour), 8 * 24 * time.Hour},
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
		"empty":                nil,
		"garbage":              []byte("{"),
		"no-newline":           raw[:len(raw)-1],
		"legacy":               []byte(`{"wall":"2026-12-02T11:00:00Z","trusted":"2026-12-02T11:00:00Z","first":"2026-12-01T09:00:00Z"}` + "\n"),
		"trailing":             append(append([]byte{}, raw...), ' '),
		"unknown":              []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"2026-12-01T09:00:00Z","open":true,"x":1}` + "\n"),
		"missing":              []byte(`{"wall":"2026-12-01T09:00:00Z","open":true}` + "\n"),
		"missing-open":         []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"2026-12-01T09:00:00Z"}` + "\n"),
		"closed-first-earlier": []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"2026-11-30T09:00:00Z","open":false}` + "\n"),
		"trusted-above-wall":   []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T10:00:00Z","first":"2026-12-01T09:00:00Z","open":true}` + "\n"),
		"zero-first":           []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"0001-01-01T00:00:00Z","open":true}` + "\n"),
		"not-a-time":           []byte(`{"wall":"x","trusted":"x","first":"x","open":true}` + "\n"),
		"first-later":          []byte(`{"wall":"2026-12-01T09:00:00Z","trusted":"2026-12-01T09:00:00Z","first":"2026-12-02T09:00:00Z","open":true}` + "\n"),
	} {
		if decodeRetentionClock(bad) != nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}
