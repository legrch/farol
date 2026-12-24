package updater

import (
	"context"
	"errors"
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
				in.helper.state.recordEffect()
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
