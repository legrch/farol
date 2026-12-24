package updater

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/modules/release/app/ports/capability"
	"github.com/legrch/farol/modules/release/app/ports/client"
	"github.com/legrch/farol/modules/release/app/ports/repo"
	release "github.com/legrch/farol/modules/release/domain"
)

type reopened struct {
	builds []release.HelperBuild
	err    error
}

// relaunching wires a recorded launcher into one relaunch-requesting attempt.
func relaunching(f *liveHelperFixture, out *reopened) liveDependencies {
	deps := f.deps()
	deps.reopen = func(ctx context.Context, config client.UpdaterConfig, build release.HelperBuild) error {
		f.event("reopen")
		if config.Files == nil || config.RelaunchArguments == nil || config.Unknown() != nil {
			return errors.New("configuration")
		}
		if err := config.Reverify(ctx, config.Request); err != nil {
			return err
		}
		out.builds = append(out.builds, build)
		return out.err
	}
	return deps
}

func liveRelaunch(t *testing.T, action string) *liveHelperFixture {
	return newLiveHelperFixture(t, func(r map[string]any) { r["action"], r["relaunch"] = action, true })
}

func (f *liveHelperFixture) run(deps liveDependencies) int {
	_, code := liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps)
	return code
}

func TestLiveHelperReopensTheUntouchedApp(t *testing.T) {
	failing := func(context.Context, execution) (*capability.UpdaterResult, error) {
		return nil, errors.New("no space left on device")
	}
	for _, c := range []struct {
		name, action string
		set          func(*liveHelperFixture)
		gone         bool
	}{
		{name: "apply failed before the exchange", action: "apply", set: func(f *liveHelperFixture) { f.execFn = failing }},
		{name: "rollback failed before the exchange", action: "rollback", set: func(f *liveHelperFixture) { f.execFn = failing }},
		{name: "execution panicked before the exchange", action: "apply", set: func(f *liveHelperFixture) {
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { panic("boom") }
		}},
		{name: "the wait ended unknown, the app is gone", action: "apply", set: func(f *liveHelperFixture) { f.waitErr = errors.New("ps timed out") }, gone: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, out := liveRelaunch(t, c.action), &reopened{}
			c.set(f)
			code := f.run(relaunching(f, out))
			want := f.captured.Source
			if c.action == "rollback" {
				want = f.captured.Target
			}
			if code != 79 || len(out.builds) != 1 || out.builds[0] != want || (f.count("gone") == 1) != c.gone || f.count("quit") != 1 {
				t.Fatal(code, out.builds, f.events)
			}
		})
	}
}

func TestLiveHelperOpensNothingItIsNotCertainAbout(t *testing.T) {
	failing := func(context.Context, execution) (*capability.UpdaterResult, error) {
		return nil, errors.New("no space left on device")
	}
	for _, c := range []struct {
		name, action string
		relaunch     bool
		set          func(*liveHelperFixture)
	}{
		{"an exchange or a launch was asked for", "apply", true, func(f *liveHelperFixture) {
			f.execFn = func(_ context.Context, in execution) (*capability.UpdaterResult, error) {
				in.helper.state.recordLaunch()
				return nil, errors.New("unknown")
			}
		}},
		{"the app was never seen to leave", "apply", true, func(f *liveHelperFixture) {
			f.waitErr, f.goneErr = errors.New("unknown"), errors.New("still running")
		}},
		{"the Quit was not observed", "apply", true, func(f *liveHelperFixture) { f.quitErr = errors.New("unknown") }},
		{"custody was lost", "apply", true, func(f *liveHelperFixture) { f.failCheck, f.checkErr = 5, errors.New("lost") }},
		{"the frame was not sent", "apply", true, func(f *liveHelperFixture) { f.emitErr = errors.New("closed") }},
		{"no relaunch was asked", "apply", false, func(f *liveHelperFixture) { f.execFn = failing }},
		{"a recovery starts from a broken swap", "recover", true, func(f *liveHelperFixture) { f.execFn = failing }},
		{"the helper panicked", "apply", true, func(f *liveHelperFixture) { f.waitPanic = "boom" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, out := liveRelaunch(t, c.action), &reopened{}
			if !c.relaunch {
				f = newLiveHelperFixture(t)
			}
			c.set(f)
			f.run(relaunching(f, out))
			if f.count("reopen") != 0 {
				t.Fatal(f.events)
			}
		})
	}
}

// The reopening is a courtesy after the attempt: it never changes the attempt's
// outcome and is not repeated.
func TestLiveHelperReopeningKeepsTheOutcomeAndRunsOnce(t *testing.T) {
	f, out := liveRelaunch(t, "apply"), &reopened{err: errors.New("LaunchServices refused")}
	f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
		return nil, errors.New("no space left on device")
	}
	if code := f.run(relaunching(f, out)); code != 79 || f.count("reopen") != 1 || len(out.builds) != 1 {
		t.Fatal(code, f.events)
	}
}

// effectRuntime answers every exchange and launch with an unknown outcome.
type effectRuntime struct{ client.UpdaterRuntime }

func (effectRuntime) Exchange(context.Context, client.HelperRecoveryEntry, client.HelperRecoveryEntry, release.HelperIdentity, release.HelperIdentity) error {
	return errors.New("unknown")
}
func (effectRuntime) LaunchTarget(context.Context, release.HelperSelfIdentity) error {
	return errors.New("unknown")
}
func (effectRuntime) LaunchPrevious(context.Context) error { return errors.New("unknown") }

type effectInstallation struct{ scriptInstallation }

func (i effectInstallation) Install(_ context.Context, _ client.UpdaterConfig, fn func(client.UpdaterRuntime) error) error {
	return fn(effectRuntime{})
}

type effectMilestone struct {
	capability.UpdaterMilestone
	effect func(context.Context, client.UpdaterRuntime) error
}

func (m effectMilestone) Execute(ctx context.Context, native client.UpdaterRuntime, _ capability.UpdaterReadiness) (*capability.UpdaterResult, error) {
	return nil, m.effect(ctx, native)
}

func TestExecuteRemembersThatAnExchangeOrALaunchWasAsked(t *testing.T) {
	for name, effect := range map[string]func(context.Context, client.UpdaterRuntime) error{
		"exchange": func(ctx context.Context, native client.UpdaterRuntime) error {
			return native.Exchange(ctx, client.EntryApp, client.EntryStaged, release.HelperIdentity{}, release.HelperIdentity{})
		},
		"target launch": func(ctx context.Context, native client.UpdaterRuntime) error {
			return native.LaunchTarget(ctx, release.HelperSelfIdentity{})
		},
		"previous launch": func(ctx context.Context, native client.UpdaterRuntime) error {
			return native.LaunchPrevious(ctx)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var events []string
			var admission repo.JournalAdmission
			var config client.UpdaterConfig
			installation := effectInstallation{scriptInstallation{events: &events, admission: &admission, config: &config}}
			owner := testState(state{})
			files := &recordFiles{bound: true, binding: release.JournalDirectory{Device: "1", Inode: "2", ParentDevice: "3", ParentInode: "4"}}
			in := execution{files: files, request: closedHelperRequestFixtureParsed(t), helper: helper{owner}, milestone: effectMilestone{effect: effect}, readiness: "ready"}
			if owner.effectRecorded() {
				t.Fatal("recorded before execution")
			}
			if _, err := testService(installation).execute(context.Background(), in); err == nil || !owner.effectRecorded() {
				t.Fatal(err, owner.effectRecorded())
			}
		})
	}
}

// An app slower to quit than the wait is still asked about while the helper has
// time left to reopen it.
func TestLiveHelperKeepsAskingAfterTheWaitEnded(t *testing.T) {
	f, out := liveRelaunch(t, "apply"), &reopened{}
	f.waitErr = errors.New("still running at the end of the wait")
	until := time.Now().Add(600 * time.Second)
	liveEntryLine(context.Background(), until, relaunching(f, out))
	if want := until.Add(-180 * time.Second); f.count("gone") != 1 || !f.waitUntil.Equal(want) || len(out.builds) != 1 {
		t.Fatal(f.waitUntil.Sub(want), out.builds, f.events)
	}
}

// scriptedExchange answers each exchange in turn.
type scriptedExchange struct {
	client.UpdaterRuntime
	answers []error
}

func (s *scriptedExchange) Exchange(context.Context, client.HelperRecoveryEntry, client.HelperRecoveryEntry, release.HelperIdentity, release.HelperIdentity) error {
	answer := s.answers[0]
	s.answers = s.answers[1:]
	return answer
}

func TestLiveHelperReopensAfterARefusedExchange(t *testing.T) {
	refused := &release.HelperRecoveryFailure{Code: "exchange_unsupported", Phase: "refused"}
	unsure := &release.HelperRecoveryFailure{Code: "exchange_uncertain", Phase: "refused", Uncertain: true}
	for _, c := range []struct {
		name    string
		answers []error
		opened  int
	}{
		{"certainly nothing moved", []error{refused}, 1},
		{"the outcome is uncertain", []error{unsure}, 0},
		{"the outcome is unclassified", []error{errors.New("unknown")}, 0},
		{"the way back was refused", []error{nil, refused}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, out := liveRelaunch(t, "apply"), &reopened{}
			f.execFn = func(ctx context.Context, in execution) (*capability.UpdaterResult, error) {
				native := watched{&scriptedExchange{answers: c.answers}, in.helper.state}
				var err error
				for range c.answers {
					err = native.Exchange(ctx, client.EntryApp, client.EntryStaged, release.HelperIdentity{}, release.HelperIdentity{})
				}
				return nil, errors.Join(errors.New("apply failed"), err)
			}
			f.run(relaunching(f, out))
			if len(out.builds) != c.opened {
				t.Fatal(out.builds, f.events)
			}
		})
	}
}

// swapping answers each exchange in turn, writes no phase and finds the trees
// as scripted.
type swapping struct {
	client.UpdaterRuntime
	exchanges      []error
	differs, blind bool
}

func (s *swapping) Exchange(context.Context, client.HelperRecoveryEntry, client.HelperRecoveryEntry, release.HelperIdentity, release.HelperIdentity) error {
	answer := s.exchanges[0]
	s.exchanges = s.exchanges[1:]
	return answer
}
func (s *swapping) WritePhase(context.Context, string) error { return errors.New("no space left") }
func (s *swapping) Rename(context.Context, client.HelperRecoveryEntry, client.HelperRecoveryEntry, release.HelperIdentity) error {
	return errors.New("no space left")
}
func (s *swapping) MatchesTree(context.Context, client.HelperRecoveryEntry, release.HelperBuild) (bool, error) {
	return !s.differs, nil
}
func (s *swapping) VerifyTree(context.Context, client.HelperRecoveryEntry, release.HelperBuild) error {
	if s.blind {
		return errors.New("tree_mismatch")
	}
	return nil
}
func (s *swapping) LaunchTarget(context.Context, release.HelperSelfIdentity) error { return nil }

// A phase that cannot be written after the swap ends the execution with the
// app closed. The slot is known from the exchanges that returned success, so
// its build is opened once.
func TestLiveHelperOpensTheSlotWhenAPhaseCannotBeWritten(t *testing.T) {
	type step func(context.Context, client.UpdaterRuntime) error
	exchange := func(ctx context.Context, n client.UpdaterRuntime) error {
		return n.Exchange(ctx, client.EntryApp, client.EntryStaged, release.HelperIdentity{}, release.HelperIdentity{})
	}
	write := func(ctx context.Context, n client.UpdaterRuntime) error { return n.WritePhase(ctx, "new_installed") }
	rename := func(ctx context.Context, n client.UpdaterRuntime) error {
		return n.Rename(ctx, client.EntryStaged, client.EntryPrevious, release.HelperIdentity{})
	}
	match := func(ctx context.Context, n client.UpdaterRuntime) error {
		_, err := n.MatchesTree(ctx, client.EntryApp, release.HelperBuild{})
		return err
	}
	verify := func(ctx context.Context, n client.UpdaterRuntime) error {
		return n.VerifyTree(ctx, client.EntryApp, release.HelperBuild{})
	}
	launch := func(ctx context.Context, n client.UpdaterRuntime) error {
		return n.LaunchTarget(ctx, release.HelperSelfIdentity{})
	}
	for _, c := range []struct {
		name, action string
		runtime      swapping
		steps        []step
		// want names the build opened, or nothing.
		want string
	}{
		{"an apply stopped after the swap", "apply", swapping{exchanges: []error{nil}}, []step{exchange, write}, "target"},
		{"an apply stopped after the target was verified", "apply", swapping{exchanges: []error{nil}}, []step{exchange, verify, match, write}, "target"},
		{"a compensated apply", "apply", swapping{exchanges: []error{nil, nil}}, []step{exchange, exchange, write}, "source"},
		{"a rollback stopped after the swap", "rollback", swapping{exchanges: []error{nil}}, []step{exchange, write}, "source"},
		{"the target did not match", "apply", swapping{exchanges: []error{nil}, differs: true}, []step{exchange, match, write}, ""},
		{"a tree did not verify", "apply", swapping{exchanges: []error{nil}, blind: true}, []step{exchange, verify, write}, ""},
		{"the exchange is uncertain", "apply", swapping{exchanges: []error{errors.New("unknown")}}, []step{exchange, write}, ""},
		{"the way back is uncertain", "apply", swapping{exchanges: []error{nil, errors.New("unknown")}}, []step{exchange, write, exchange}, ""},
		{"a launch was asked for", "apply", swapping{exchanges: []error{nil}}, []step{exchange, launch, write}, ""},
		{"something else than a phase failed", "apply", swapping{exchanges: []error{nil}}, []step{exchange, rename}, ""},
		{"a recovery", "recover", swapping{exchanges: []error{nil}}, []step{exchange, write}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, out := liveRelaunch(t, c.action), &reopened{}
			f.execFn = func(ctx context.Context, in execution) (*capability.UpdaterResult, error) {
				scripted := c.runtime
				native := watched{&scripted, in.helper.state}
				for _, run := range c.steps {
					_ = run(ctx, native)
				}
				return nil, errors.New("apply failed")
			}
			f.run(relaunching(f, out))
			var want []release.HelperBuild
			switch c.want {
			case "source":
				want = []release.HelperBuild{f.captured.Source}
			case "target":
				want = []release.HelperBuild{f.captured.Target}
			}
			if !slices.Equal(out.builds, want) {
				t.Fatal(out.builds, f.events)
			}
		})
	}
}
