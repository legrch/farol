package process

import (
	"bytes"
	"testing"
)

func TestObservationCompletionKeepsCleanupEvidenceApart(t *testing.T) {
	base := Observation{
		Root:              RootExited,
		Waited:            true,
		OutputDrained:     true,
		GroupCleanup:      CleanupConfirmed,
		DescendantCleanup: CleanupConfirmed,
	}
	for name, test := range map[string]struct {
		change func(*Observation)
		want   State
	}{
		"confirmed without a supervisor": {func(*Observation) {}, Terminal},
		"confirmed supervised exit":      {func(o *Observation) { o.Supervisor = SupervisorExited }, Terminal},
		"unverified supervised exit": {func(o *Observation) {
			o.Supervisor, o.DescendantCleanup = SupervisorExited, CleanupUnverified
		}, Exited},
		"unverified without a supervisor": {func(o *Observation) { o.DescendantCleanup = CleanupUnverified }, Unknown},
		"pending cleanup": {func(o *Observation) {
			o.Supervisor, o.GroupCleanup = SupervisorExited, CleanupPending
		}, Unknown},
		"running supervisor": {func(o *Observation) { o.Supervisor = SupervisorRunning }, Unknown},
		"unknown supervisor": {func(o *Observation) { o.Supervisor = SupervisorUnknown }, Unknown},
		"running root":       {func(o *Observation) { o.Root = RootRunning }, Unknown},
		"not waited":         {func(o *Observation) { o.Waited = false }, Unknown},
		"undrained":          {func(o *Observation) { o.OutputDrained = false }, Unknown},
	} {
		o := base
		test.change(&o)
		if got := o.Completed(); got != test.want {
			t.Error(name, got)
		}
	}
}

// everyObservation visits every combination of the closed values and of the facts
// of an end, those at and beyond its bounds included.
func everyObservation(visit func(Observation)) {
	code := func(v int) *int { return &v }
	for _, supervisor := range []SupervisorState{"", SupervisorRunning, SupervisorExited, SupervisorUnknown} {
		for _, root := range []RootState{RootRunning, RootExited} {
			for _, group := range []Cleanup{CleanupPending, CleanupConfirmed, CleanupUnverified} {
				for _, descendant := range []Cleanup{CleanupPending, CleanupConfirmed, CleanupUnverified} {
					for _, waited := range []bool{false, true} {
						for _, drained := range []bool{false, true} {
							for _, exit := range []*int{nil, code(-1), code(0), code(255), code(256)} {
								for _, signal := range []int{-1, 0, 1, 128, 129} {
									visit(Observation{
										Supervisor:        supervisor,
										Root:              root,
										GroupCleanup:      group,
										DescendantCleanup: descendant,
										Waited:            waited,
										OutputDrained:     drained,
										ExitCode:          exit,
										ExitSignal:        signal,
									})
								}
							}
						}
					}
				}
			}
		}
	}
}

// answered is the rule as the RPC adapter of a read held it before the domain
// did, statement by statement.
func answered(o Observation, state State) bool {
	if o.ExitSignal < 0 || o.ExitSignal > 128 {
		return false
	}
	if o.Supervisor == SupervisorExited && (o.Root != RootExited || !o.Waited || !o.OutputDrained) {
		return false
	}
	if state != Unknown && o.Supervisor == SupervisorUnknown {
		return false
	}
	supervisorPending := o.Root == RootExited && o.Supervisor == SupervisorRunning
	if state == Running && !supervisorPending && (o.GroupCleanup == CleanupUnverified || o.DescendantCleanup == CleanupUnverified) {
		return false
	}
	if o.ExitCode != nil && (*o.ExitCode < 0 || *o.ExitCode > 255) {
		return false
	}
	if o.Root == RootRunning {
		if o.Waited || o.ExitCode != nil || o.ExitSignal != 0 || o.GroupCleanup == CleanupConfirmed || o.DescendantCleanup == CleanupConfirmed || (state == Terminal || state == Exited) {
			return false
		}
	} else if o.Root == RootExited {
		if !o.Waited || (o.ExitCode == nil) == (o.ExitSignal == 0) || o.GroupCleanup == CleanupPending || o.DescendantCleanup == CleanupPending || (state == Running && !supervisorPending) {
			return false
		}
	}
	if state == Terminal && (o.Supervisor == SupervisorRunning || o.GroupCleanup != CleanupConfirmed || o.DescendantCleanup != CleanupConfirmed || !o.OutputDrained) {
		return false
	}
	return state != Exited || o.Root == RootExited && o.Supervisor == SupervisorExited && o.OutputDrained &&
		(o.GroupCleanup == CleanupUnverified || o.DescendantCleanup == CleanupUnverified)
}

// admitted is the state-free part as the service of a read held it.
func admitted(o Observation) bool {
	if o.Supervisor == SupervisorExited && (o.Root != RootExited || !o.Waited || !o.OutputDrained) {
		return false
	}
	if o.Root == RootRunning {
		return !o.Waited && o.ExitCode == nil && o.ExitSignal == 0 && o.GroupCleanup != CleanupConfirmed && o.DescendantCleanup != CleanupConfirmed
	}
	return o.Waited && (o.ExitCode != nil && *o.ExitCode >= 0 && *o.ExitCode <= 255 && o.ExitSignal == 0 || o.ExitCode == nil && o.ExitSignal > 0 && o.ExitSignal <= 128) && o.GroupCleanup != CleanupPending && o.DescendantCleanup != CleanupPending
}

func TestConsistentAnswersAsTheAdapterAndTheServiceDid(t *testing.T) {
	allowed := map[State]int{}
	everyObservation(func(o Observation) {
		if got, want := o.Coherent(), admitted(o); got != want {
			t.Fatalf("coherent %v, was %v: %+v", got, want, o)
		}
		for _, state := range []State{Running, Terminal, Exited, Unknown} {
			got, want := o.Consistent(state), answered(o, state)
			if got != want {
				t.Fatalf("%s %v, was %v: %+v", state, got, want, o)
			}
			if got {
				allowed[state]++
			}
		}
	})
	for _, state := range []State{Running, Terminal, Exited, Unknown} {
		if allowed[state] == 0 {
			t.Fatal("no facts allow", state)
		}
	}
}

func TestConsistentRefusesAnUnknownWord(t *testing.T) {
	base := Observation{
		Root:              RootRunning,
		GroupCleanup:      CleanupPending,
		DescendantCleanup: CleanupPending,
	}
	if !base.Consistent(Running) || base.Consistent("other") || base.Consistent("") {
		t.Fatal("state")
	}
	for name, change := range map[string]func(*Observation){
		"supervisor": func(o *Observation) { o.Supervisor = "other" },
		"root":       func(o *Observation) { o.Root = "other" },
		"group":      func(o *Observation) { o.GroupCleanup = "" },
		"descendant": func(o *Observation) { o.DescendantCleanup = "other" },
	} {
		o := base
		change(&o)
		if o.Coherent() || o.Consistent(Unknown) {
			t.Error(name)
		}
	}
}

func TestSupervisorObservationValidation(t *testing.T) {
	code := 0
	base := Observation{
		Handle:            "child",
		Supervisor:        SupervisorExited,
		Root:              RootExited,
		Waited:            true,
		ExitCode:          &code,
		OutputDrained:     true,
		GroupCleanup:      CleanupUnverified,
		DescendantCleanup: CleanupUnverified,
	}
	if !base.Answers("child", Window{}) || base.Completed() != Exited {
		t.Fatal("valid supervised result rejected")
	}
	for _, change := range []func(*Observation){
		func(o *Observation) { o.Supervisor = "other" },
		func(o *Observation) {
			o.Root, o.Waited, o.ExitCode = RootRunning, false, nil
		},
		func(o *Observation) { o.OutputDrained = false },
		func(o *Observation) { o.Waited = false },
		func(o *Observation) { o.ExitSignal = 9 },
	} {
		bad := base
		change(&bad)
		if bad.Answers("child", Window{}) {
			t.Fatal("contradictory supervisor facts accepted", bad)
		}
	}
}

// Between the end of a command and the end of its supervisor the cleanup is not
// proven, but it is not pending either.
func TestAnEndedCommandUnderItsSupervisor(t *testing.T) {
	code := 0
	out := Observation{
		Handle:            "child",
		Supervisor:        SupervisorRunning,
		Root:              RootExited,
		Waited:            true,
		ExitCode:          &code,
		OutputDrained:     true,
		GroupCleanup:      CleanupUnverified,
		DescendantCleanup: CleanupUnverified,
	}
	if !out.Answers("child", Window{}) {
		t.Fatal("a known end rejected")
	}
	out.GroupCleanup, out.DescendantCleanup = CleanupPending, CleanupPending
	if out.Answers("child", Window{}) {
		t.Fatal("an ended command with a cleanup pending accepted")
	}
}

func TestSliceCopiesBoundedWindows(t *testing.T) {
	o := Observation{
		Stdout: bytes.Repeat([]byte{'a'}, WindowBytes+2),
		Stderr: []byte("err"),
	}
	stdout, stderr := o.Slice(Window{
		StdoutOffset: 1,
		StderrOffset: 3,
	})
	if len(stdout) != WindowBytes || len(stderr) != 0 {
		t.Fatal("window bounds", len(stdout), len(stderr))
	}
	stdout[0] = 'b'
	if o.Stdout[1] != 'a' {
		t.Fatal("the window shares the stream")
	}
}

func TestDoubtfulAndLiveStates(t *testing.T) {
	for name, test := range map[string]struct {
		o        Observation
		doubtful bool
		live     State
	}{
		"running": {Observation{
			Root:              RootRunning,
			GroupCleanup:      CleanupPending,
			DescendantCleanup: CleanupPending,
		}, false, Running},
		"unknown supervisor": {Observation{
			Supervisor: SupervisorUnknown,
			Root:       RootRunning,
		}, true, Running},
		"unverified alone": {Observation{
			Root:         RootRunning,
			GroupCleanup: CleanupUnverified,
		}, true, Unknown},
		"ended undrained": {Observation{Root: RootExited}, true, Unknown},
		"under supervisor": {Observation{
			Supervisor:   SupervisorRunning,
			Root:         RootExited,
			GroupCleanup: CleanupUnverified,
		}, false, Running},
		"confirmed": {Observation{
			Root:              RootExited,
			Waited:            true,
			OutputDrained:     true,
			GroupCleanup:      CleanupConfirmed,
			DescendantCleanup: CleanupConfirmed,
		}, false, Terminal},
	} {
		if test.o.Doubtful() != test.doubtful || test.o.Live(false) != test.live || test.o.Live(true) != Unknown {
			t.Error(name, test.o.Doubtful(), test.o.Live(false))
		}
	}
}

func TestSameEndTellsEndsApart(t *testing.T) {
	code, other := 0, 1
	base := Observation{
		Handle:      "child",
		Root:        RootExited,
		ExitCode:    &code,
		StdoutBytes: 3,
	}
	same := base
	equal := 0
	same.ExitCode, same.Stdout = &equal, []byte("page")
	if !base.SameEnd(same) {
		t.Fatal("pages of one end told apart")
	}
	for _, change := range []func(*Observation){
		func(o *Observation) { o.ExitCode = &other },
		func(o *Observation) { o.ExitCode = nil },
		func(o *Observation) { o.StdoutBytes++ },
		func(o *Observation) { o.TimedOut = true },
	} {
		next := base
		change(&next)
		if base.SameEnd(next) {
			t.Fatal("another end taken for the same", next)
		}
	}
}
