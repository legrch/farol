//go:build unix

package execution

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Original native runtime/physical disposable route fixture, with a symbolic
// boot-composed measurement port. This does not qualify a process observation.
func TestRelaunchSelfMeasurementUsesCapturedPortAndOriginalBound(t *testing.T) {
	for _, fault := range []string{"none", "missing", "wrong-pid", "empty-start", "failed"} {
		t.Run(fault, func(t *testing.T) {
			f := newLifecycleFixture(t)
			cause := errors.New("measurement failed")
			calls := 0
			f.config.MeasureSelf = func(_ context.Context, until time.Time) (release.HelperSelfIdentity, error) {
				calls++
				if until.After(f.config.Until) {
					t.Fatal("measurement renewed the original bound")
				}
				self := release.HelperSelfIdentity{PID: int64(os.Getpid()), ProcessStart: "declared fixture birth"}
				switch fault {
				case "wrong-pid":
					self.PID++
				case "empty-start":
					self.ProcessStart = ""
				case "failed":
					return self, cause
				}
				return self, nil
			}
			if fault == "missing" {
				f.config.MeasureSelf = nil
			}
			var kept client.HelperRelaunchEffects
			err := withInstallation(context.Background(), f.config, func(context.Context) error { return nil }, func(native client.HelperInstallationRuntime) error {
				kept = native.(client.HelperRelaunchEffects)
				self, err := kept.SelfIdentity(context.Background())
				if fault == "none" {
					if err != nil || self.PID != int64(os.Getpid()) || self.ProcessStart != "declared fixture birth" {
						t.Fatal("boot measurement lost", self, err)
					}
					return nil
				}
				if err == nil || self != (release.HelperSelfIdentity{}) {
					t.Fatal("unqualified self accepted", self, err)
				}
				if fault == "failed" && !errors.Is(err, cause) {
					t.Fatal("measurement cause lost")
				}
				return err
			})
			if (fault == "none") != (err == nil) {
				t.Fatal("measurement uncertainty changed", err)
			}
			want := 1
			if fault == "missing" {
				want = 0
			}
			if calls != want {
				t.Fatal("measurement omitted or repeated", calls)
			}
			if _, err := kept.SelfIdentity(context.Background()); err == nil || calls != want {
				t.Fatal("escaped runtime reentered measurement")
			}
		})
	}
}

func TestLaunchArgumentsMustNameTheVerifiedImage(t *testing.T) {
	request := release.HelperRequest{Home: "/Users/owner"}
	hint := "--farol-installed-update-relaunch={}"
	capture := "/Users/owner/Library/Application Support/io.github.legrch.farol/installed-updates/op/launch-Farol.app"
	for _, tc := range []struct {
		name   string
		shared bool
		app    string
		want   bool
	}{
		{"slot install opens the owner slot", false, "/Users/owner/Applications/Farol.app", true},
		{"slot install refuses another app", false, "/Applications/Other.app", false},
		{"shared install opens the verified permanent slot", true, "/Applications/Farol.app", true},
		{"shared install refuses the private capture as a second app", true, capture, false},
		{"shared install refuses the owner slot", true, "/Users/owner/Applications/Farol.app", false},
		{"shared install refuses an empty path", true, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"/usr/bin/open", "-a", tc.app, "--args", hint}
			if got := launchBound(request, tc.shared, args); got != tc.want {
				t.Fatalf("launchBound = %v, want %v", got, tc.want)
			}
		})
	}
	if launchBound(release.HelperRequest{Home: "/Users/owner"}, false, []string{"/usr/bin/open", "-n", "-a", "/Users/owner/Applications/Farol.app", "--args", hint}) {
		t.Fatal("an ordinary relaunch asked for a second instance")
	}
	if launchBound(request, false, []string{"/usr/bin/open", "-a"}) {
		t.Fatal("short argument list accepted")
	}
	if launchBound(release.HelperRequest{}, false, []string{"/usr/bin/open", "-a", "/Applications/Farol.app", "--args", hint}) {
		t.Fatal("request without a home accepted")
	}
}

func TestSidecarArgumentsStayBoundToRequestAndImage(t *testing.T) {
	mode := "sidecar-only"
	r := release.HelperRequest{Home: "/Users/owner", RelaunchPresentation: &mode}
	base := []string{"/usr/bin/open", "-a", r.Home + "/Applications/Farol.app", "--args", "--farol-installed-update-relaunch={}"}
	args := append(append([]string(nil), base...), "--preview-window-mode=secondary-visible", "--sidecar-display-only")
	if !launchBound(r, false, args) || launchBound(r, false, base) {
		t.Fatal("requested presentation lost")
	}
	r.RelaunchPresentation = nil
	if launchBound(r, false, args) {
		t.Fatal("unsolicited presentation admitted")
	}
	r.RelaunchPresentation = &mode
	args[2] = "/Applications/Other.app"
	if launchBound(r, false, args) {
		t.Fatal("presentation redirected verified image")
	}
}

// Native witness for the relaunch Milestone. It is gated: a real apply to
// verified over scratch bundles on the real filesystem, the real journal, the
// real tree and identity verification, then the relaunch through Execute. It
// never runs Farol, Electron or any installed app, and it signals only the exact
// pid it started.
//
// What is NOT exercised here: LaunchServices. The identity policy requires the
// production bundle id, which an owner's running Farol also carries, so a
// scratch bundle launched through /usr/bin/open would collide with it. The open
// is therefore replaced by a direct exec of the installed scratch executable
// with the very argument open would pass. Whether LaunchServices starts the
// image is the platform's contract, as for Sparkle and Squirrel.Mac.
func requireNative(t *testing.T) {
	t.Helper()
	if os.Getenv("FAROL_RELAUNCH_NATIVE") != "1" {
		t.Skip("set FAROL_RELAUNCH_NATIVE=1 to run the real-filesystem relaunch witness")
	}
}

// spawnOpen stands in for /usr/bin/open: it runs the fences like the production
// open, starts the installed scratch executable and reports a nonzero status
// when exit is set.
type spawnOpen struct {
	app    string
	exit   error // returned instead of starting anything, like a nonzero open
	opens  int
	cmd    *exec.Cmd
	reaped chan struct{}
	t      *testing.T
}

func (p *spawnOpen) open(ctx context.Context, _ time.Time, arguments []string, fence func(context.Context) error) error {
	p.opens++
	if err := fence(ctx); err != nil {
		return err
	}
	if p.exit != nil {
		return p.exit
	}
	cmd := exec.Command(p.app+"/Contents/MacOS/Sleeper", arguments[5])
	cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin"}
	if err := cmd.Start(); err != nil {
		return err
	}
	p.cmd, p.reaped = cmd, make(chan struct{})
	reaped := p.reaped
	go func() { _ = cmd.Wait(); close(reaped) }()
	p.t.Cleanup(func() {
		// Exact pid only; a no-op once the process is already gone.
		_ = cmd.Process.Kill()
		<-reaped
	})
	return fence(ctx)
}

func (p *spawnOpen) alive() bool {
	select {
	case <-p.reaped:
		return false
	default:
		return syscall.Kill(p.cmd.Process.Pid, 0) == nil
	}
}

// The whole Milestone, end to end: a real apply to verified over scratch
// bundles, then the relaunch through Execute. The process that runs is the
// installed target's executable, started with the protocol hint, and a returned
// zero open completes the journal. A nonzero open is the clean launch_failed.
func TestNativeMilestoneRelaunchEndToEnd(t *testing.T) {
	requireNative(t)
	exe := scratchExecutable(t, "good")
	for _, tc := range []struct {
		name string
		exit error
	}{
		{"zero open completes", nil},
		{"nonzero open is launch_failed", fail("launch_failed", false, false, errors.New("open exited with status 1"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spawn := &spawnOpen{t: t, exit: tc.exit}
			f := newRelaunchLifecycle(t, exe, func(*relaunchLifecycle) openFunc { return spawn.open })
			spawn.app = f.app
			m, ready := f.prepare(t, "apply", true)
			result, err := f.run(t, m, ready)
			if err != nil {
				t.Fatal(describe(err))
			}
			if spawn.opens != 1 {
				t.Fatal("expected exactly one open", spawn.opens)
			}
			if tc.exit != nil {
				if result == nil || *result != (executionapp.Result{Phase: "launch_requested", Code: "launch_failed"}) {
					t.Fatal("a nonzero open was not the clean launch_failed", result)
				}
				f.physical(t, f.repo, "launch_requested")
				return
			}
			if result == nil || *result != (executionapp.Result{Phase: "completed"}) {
				t.Fatal("a zero open did not complete", result)
			}
			f.physical(t, f.repo, "completed")
			if !spawn.alive() {
				t.Fatal("the launched process was not left running")
			}
			lifecycleRequireTree(t, f.app, f.target)
		})
	}
}

// journalAt answers every read with the operation at one phase.
type journalAt release.Journal

func (j journalAt) ReadHelper(context.Context) (*release.JournalView, error) {
	value := release.Journal(j)
	return &release.JournalView{Value: &value, Revision: "1"}, nil
}

// The first launch of a verified target asks for a new instance too: the
// launcher waiting for this helper still runs from the bundle swapped out of the
// slot, and without -n LaunchServices may only activate it.
func TestLaunchTargetAsksForANewInstance(t *testing.T) {
	f := newCompositionFixture(t)
	app := filepath.Join(f.config.Files.Applications.Name(), "Farol.app")
	writeLifecycleVector(t, app, "oracle.xml", "")
	request := f.config.Request
	request.Schema, request.Action, request.Home = "farol.installed-update/1", "apply", f.root
	request.Source = request.Target
	request.Target = release.HelperBuild{Digest: treeDigest(t, app), Version: "1.2.3-preview.4", BuildID: strings.Repeat("a", 64)}
	request.Drain = release.HelperDrain{Status: "reconciled", AcceptedSource: request.Source.BuildID, AcceptedTarget: request.Target.BuildID}
	request.PID, request.ProcessStart, request.WaitSeconds, request.Relaunch = 123, "symbolic-process-start", 30, true
	f.owner.request, f.config.Request = request, request
	bound, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocol.JSONCodec{}}.Bind(context.Background(), requestWire(t, request))
	must(t, err)
	f.config.verifyExecutables = func(context.Context, time.Time, string) error { return nil }
	f.config.MeasureSelf = func(context.Context, time.Time) (release.HelperSelfIdentity, error) {
		return release.HelperSelfIdentity{PID: int64(os.Getpid()), ProcessStart: "birth"}, nil
	}
	f.config.RelaunchArguments = func(ctx context.Context, self release.HelperSelfIdentity) ([]string, error) {
		return bound.BuildRelaunchArguments(ctx, "completed", self)
	}
	var opened [][]string
	f.config.open = func(ctx context.Context, _ time.Time, arguments []string, fence func(context.Context) error) error {
		opened = append(opened, arguments)
		return fence(ctx)
	}
	reader := journalAt{Operation: operation(request), Phase: "launch_requested"}
	must(t, withReader(context.Background(), f.config, reader, func(ctx context.Context) error { return ctx.Err() }, func(native client.HelperRecoveryRuntime) error {
		r := native.(*runtime)
		self, err := r.SelfIdentity(context.Background())
		if err != nil {
			return err
		}
		return r.LaunchTarget(context.Background(), self)
	}))
	if len(opened) != 1 || opened[0][1] != "-n" || opened[0][3] != f.root+"/Applications/Farol.app" {
		t.Fatal(opened)
	}
}

// An abandoned helper opens the app it left installed. The fixture is a
// disposable slot and the launch is recorded, never run.
func TestReopenLaunchesOnlyTheVerifiedInstalledBuild(t *testing.T) {
	for _, c := range []struct {
		name, action, phase string
		shared              bool
		changed             bool
		// fresh is the target an apply put in the slot; unsigned fails its
		// executable signatures.
		fresh, unsigned bool
	}{
		{name: "apply", action: "apply", phase: "rollback_completed"},
		{name: "rollback", action: "rollback", phase: "completed"},
		{name: "changed app", action: "apply", changed: true},
		{name: "changed target", action: "rollback", changed: true},
		{name: "the target just installed", action: "apply", phase: "completed", fresh: true},
		{name: "the target just installed, badly signed", action: "apply", fresh: true, unsigned: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newCompositionFixture(t)
			app := filepath.Join(f.config.Files.Applications.Name(), "Farol.app")
			writeLifecycleVector(t, app, "oracle.xml", "")
			installed := release.HelperBuild{Digest: treeDigest(t, app), Version: "1.2.3-preview.4", BuildID: strings.Repeat("a", 64)}
			request := f.config.Request
			request.Schema, request.Action, request.Home = "farol.installed-update/1", c.action, f.root
			other := request.Target
			if c.action == "apply" && !c.fresh {
				request.Source, request.Target = installed, other
			} else {
				request.Target = installed
			}
			request.Drain = release.HelperDrain{Status: "reconciled", AcceptedSource: request.Source.BuildID, AcceptedTarget: request.Target.BuildID}
			request.PID, request.ProcessStart, request.WaitSeconds, request.Relaunch = 123, "symbolic-process-start", 30, true
			f.owner.request, f.config.Request = request, request
			bound, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocol.JSONCodec{}}.Bind(context.Background(), requestWire(t, request))
			must(t, err)
			if c.changed {
				must(t, os.WriteFile(filepath.Join(app, "Contents/Resources/app/added"), []byte("x"), 0600))
			}
			var opened [][]string
			var signed []string
			f.config.verifyExecutables = func(_ context.Context, _ time.Time, slot string) error {
				signed = append(signed, slot)
				if c.unsigned {
					return errors.New("bad signature")
				}
				return nil
			}
			self := release.HelperSelfIdentity{PID: int64(os.Getpid()), ProcessStart: "birth"}
			f.config.MeasureSelf = func(context.Context, time.Time) (release.HelperSelfIdentity, error) { return self, nil }
			f.config.RelaunchArguments = func(ctx context.Context, self release.HelperSelfIdentity) ([]string, error) {
				return bound.BuildRelaunchArguments(ctx, "completed", self)
			}
			f.config.open = func(ctx context.Context, _ time.Time, arguments []string, fence func(context.Context) error) error {
				opened = append(opened, arguments)
				return fence(ctx)
			}
			err = reopen(context.Background(), f.config, func(ctx context.Context) error { return ctx.Err() }, installed)
			if c.fresh && len(signed) != 1 || !c.fresh && len(signed) != 0 {
				t.Fatal("executable signatures", signed)
			}
			if c.changed || c.unsigned {
				if err == nil || len(opened) != 0 {
					t.Fatal("an unverified app was opened", err, opened)
				}
				return
			}
			if err != nil || len(opened) != 1 {
				t.Fatal(err, opened)
			}
			hint := opened[0][len(opened[0])-1]
			// -n: the launcher waiting for this helper runs from this same bundle.
			if opened[0][1] != "-n" || opened[0][3] != f.root+"/Applications/Farol.app" || !strings.Contains(hint, `"phase":"`+c.phase+`"`) {
				t.Fatal(opened)
			}
			if c.action == "apply" && !strings.Contains(hint, `"buildId":"`+installed.BuildID+`"`) {
				t.Fatal("the hint does not name the opened build", hint)
			}
			if _, err := os.Stat(filepath.Join(f.path, "journal.json")); !os.IsNotExist(err) {
				t.Fatal("a journal was written", err)
			}
		})
	}
}
