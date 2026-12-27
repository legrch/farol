//go:build darwin || linux

package updater

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/install"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/profile"
)

// homeFixture is one disposable home with a synthetic installation and profile.
// The walk, the profile checks, the leases, the marker, the receipts and the
// desktop's process are real; the lifetime lock and the Computer drain are not.
type homeFixture struct {
	home, state, updates, app, marker string
	s                                 initiatorState
	claim                             *lifetimeFixture
	claims, signals                   int
	session                           *updater.ClosedCommand
	alone                             func() error
	boot                              string // what the marker says of it
}

func newHome(t *testing.T) *homeFixture {
	t.Helper()
	// The production profile walk rejects shared writable ancestors such as
	// /tmp. Prefer the runner's private temporary area when supplied.
	if dir := os.Getenv("RUNNER_TEMP"); filepath.IsAbs(dir) {
		t.Setenv("TMPDIR", dir)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	requireBindingSetup(t, err)
	for parent := home; ; parent = filepath.Dir(parent) {
		var st unix.Stat_t
		requireBindingSetup(t, unix.Lstat(parent, &st))
		if st.Mode&07022 != 0 || st.Uid != 0 && int(st.Uid) != os.Geteuid() {
			t.Skip("host temporary directory ancestry does not permit the physical profile walk")
		}
		if parent == "/" {
			break
		}
	}
	f := openHome(home)
	for _, path := range []string{f.updates, f.app + "/Contents/Resources/app", f.mutation(), f.state + "/go-core/computer", f.state + "/go-core/chat", f.state + "/go-core/task", home + "/recovery"} {
		requireBindingSetup(t, os.MkdirAll(path, 0700))
	}
	for path, data := range map[string]string{
		f.app + "/Contents/Info.plist": bundlePlist, f.app + "/Contents/Resources/app/build-identity.json": bundleIdentity,
		f.state + "/config.json": `{"enabled":true}`, f.state + "/promotion.lease": "", f.state + "/go-core/profile.json": bindingV2,
	} {
		requireBindingSetup(t, os.WriteFile(path, []byte(data), 0600))
	}
	return f
}

func openHome(home string) *homeFixture {
	user := home + "/Library/Application Support/io.github.legrch.farol"
	f := &homeFixture{home: home, state: user + "/farol-state", updates: user + "/installed-updates", app: home + "/Applications/Farol.app", claim: &lifetimeFixture{}, boot: thisBoot()}
	f.marker = f.state + "/running.json"
	f.s = initiatorState{
		claim:         func(context.Context, string) (ProfileClaim, error) { f.claims++; return f.claim, nil },
		refusePending: func(profile.Binding) error { return nil },
		readers: func(string) handoff.WorkReaders {
			return handoff.WorkReaders{
				Settings: func([]byte) (*int64, error) { return nil, nil },
				Tasks:    func([]byte) (bool, error) { return true, nil },
				Journal:  func([]byte, string, bool) (bool, error) { return true, nil },
			}
		},
		drain: func(_ context.Context, _ string, current func() error) (ComputerDrain, error) {
			return &preservationDrain{path: f.mutation()}, current()
		},
		waits:  wait.Waits{},
		open:   func(pid int) (client.UpdaterProbe, error) { return probe.New(pid) },
		quit:   func(pid int) error { f.signals++; return unix.Kill(pid, unix.SIGTERM) },
		booted: new(verification.Extractions).Booted,
		// The child is this test, which stands in for the application.
		image: func(context.Context, int) (string, error) { return f.app + "/Contents/MacOS/Farol", nil },
	}
	return f
}

func (f *homeFixture) mutation() string {
	return f.state + "/secure-mcp-connector/computer-authority/execution-fence-mutation.lock"
}

func (f *homeFixture) local(ctx context.Context, prepare prepare, run func(context.Context, *LocalOwners) error) error {
	return f.s.local(ctx, slotted{home: f.home, location: "legacy", source: bundleBuild, session: f.session, alone: f.alone}, prepare, run)
}

// tree is every file of the home with its content.
func (f *homeFixture) tree(t *testing.T) map[string]string {
	t.Helper()
	all := map[string]string{}
	requireBindingSetup(t, filepath.WalkDir(f.home, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			all[path] = "directory"
			return err
		}
		data, err := os.ReadFile(path)
		all[path] = string(data)
		return err
	}))
	return all
}

const millis = "2006-01-02T15:04:05.000Z"

// desktop starts a child of this test as the running application and writes the
// marker that names it.
func (f *homeFixture) desktop(t *testing.T, mode string) (pid int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDesktopProcess$")
	cmd.Env = append(os.Environ(), "FAROL_TEST_DESKTOP="+mode, "FAROL_TEST_STATE="+f.state)
	cmd.Stderr = os.Stderr
	ready, err := cmd.StdoutPipe()
	requireBindingSetup(t, err)
	requireBindingSetup(t, cmd.Start())
	exited := make(chan struct{})
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })
	go func() { _, _ = cmd.Process.Wait(); close(exited) }()
	var line [1]byte
	_, err = ready.Read(line[:])
	requireBindingSetup(t, err)
	pid = cmd.Process.Pid
	p, err := probe.New(pid)
	requireBindingSetup(t, err)
	until := time.Now().Add(10 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), until)
	defer cancel()
	identity, err := (wait.Waits{}).Measure(ctx, until, pid, p, Clock{})
	requireBindingSetup(t, err)
	f.mark(t, pid, identity.ProcessStart)
	return pid
}

func (f *homeFixture) mark(t *testing.T, pid int, start string) {
	t.Helper()
	requireBindingSetup(t, os.WriteFile(f.marker, markerOf(pid, start, f.boot, time.Now()), 0600))
}

// thisBoot is the start of this machine, as the desktop writes it.
func thisBoot() string {
	at, _ := new(verification.Extractions).Booted()
	return strconv.FormatInt(at, 10)
}

func markerOf(pid int, start, boot string, at time.Time) []byte {
	return fmt.Appendf(nil, `{"schema":1,"pid":%d,"startedAt":%q,"bootTime":%s,"processStart":%q}`+"\n", pid, at.UTC().Format(millis), boot, start)
}

func quitOf(at time.Time, drained bool) []byte {
	return fmt.Appendf(nil, `{"schema":1,"at":%q,"drained":%t,"unconfirmed":[]}`, at.UTC().Format(millis), drained)
}

// closeDesktop writes what a closed desktop leaves behind.
func closeDesktop(state, mode string) error {
	marker, err := os.ReadFile(state + "/running.json")
	if err != nil {
		return err
	}
	name := state + "/last-quit.json"
	quit := quitOf(time.Now(), mode != "not drained")
	switch mode {
	case "stale receipt":
		quit = quitOf(time.Now().Add(-time.Hour), true)
	case "earlier receipt", "no receipt":
		// The last run's receipt stays, or none at all.
		return os.Remove(state + "/running.json")
	}
	if err := os.WriteFile(name, quit, 0600); err != nil {
		return err
	}
	var own, receipt unix.Stat_t
	if err := errors.Join(unix.Stat(state, &own), unix.Stat(name, &receipt)); err != nil {
		return err
	}
	number := func(value uint64) string { return strconv.FormatUint(value, 10) }
	closed, err := json.Marshal(map[string]any{
		"schema": 1, "marker": string(marker), "lastQuitSha256": fmt.Sprintf("%x", sha256.Sum256(quit)),
		"stateDevice": number(uint64(own.Dev)), "stateInode": number(own.Ino), "quitDevice": number(uint64(receipt.Dev)), "quitInode": number(receipt.Ino),
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(state+"/last-closed.json", closed, 0600); err != nil {
		return err
	}
	if mode == "another desktop" {
		return os.WriteFile(state+"/running.json", markerOf(1<<20, "Mon Jan  5 10:00:00 2026", thisBoot(), time.Now()), 0600)
	}
	return os.Remove(state + "/running.json")
}

// TestDesktopProcess is the child of the tests here, never an application.
func TestDesktopProcess(t *testing.T) {
	mode := os.Getenv("FAROL_TEST_DESKTOP")
	if mode == "" {
		t.Skip("child process only")
	}
	asked := make(chan os.Signal, 2)
	signal.Notify(asked, unix.SIGTERM)
	_, _ = os.Stdout.Write([]byte("\n"))
	for {
		select {
		case <-asked:
			if mode == "ignores the signal" {
				continue
			}
			if err := closeDesktop(os.Getenv("FAROL_TEST_STATE"), mode); err != nil {
				os.Stderr.WriteString(err.Error())
				os.Exit(1)
			}
			os.Exit(0)
		case <-time.After(time.Minute):
			os.Exit(2)
		}
	}
}

// quitOnce is what the command does with a site before the claim.
func quitOnce(wait time.Duration) prepare {
	return func(ctx context.Context, at client.ClosedSite) (time.Time, error) {
		if err := errors.Join(at.Pending(ctx), at.Selected(ctx)); err != nil {
			return time.Time{}, err
		}
		request, err := at.Desktop(ctx)
		if err != nil || request == nil {
			return time.Time{}, err
		}
		until := time.Now().Add(wait)
		closure, err := at.Quit(ctx, until, func() bool { return true })
		if err != nil {
			return time.Time{}, err
		}
		if closure.Desktop != request.Desktop || closure.Receipt.StartedAt != request.StartedAt || closure.Receipt.LastQuitSHA256 == request.PreviousReceipt {
			return time.Time{}, errors.New("another desktop or an old receipt")
		}
		if _, again := at.Quit(ctx, until, func() bool { return true }); again == nil {
			return time.Time{}, errors.New("a second Quit")
		}
		return until, nil
	}
}

func codeOf(err error) delivery.Code {
	var failure *delivery.Failure
	if !errors.As(err, &failure) {
		return ""
	}
	return failure.Code
}

func TestSiteAsksTheMarkedDesktopOnce(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		code    delivery.Code
		signals int
		claims  int
	}{
		{mode: "normal", signals: 1, claims: 1},
		{mode: "ignores the signal", code: delivery.ExitUnconfirmed, signals: 1},
		{mode: "no receipt", code: delivery.QuitUnconfirmed, signals: 1},
		{mode: "stale receipt", code: delivery.QuitUnconfirmed, signals: 1},
		{mode: "earlier receipt", code: delivery.QuitUnconfirmed, signals: 1},
		{mode: "not drained", code: delivery.QuitUnconfirmed, signals: 1},
		{mode: "another desktop", code: delivery.QuitUnconfirmed, signals: 1},
		{mode: "exit seen too late", code: delivery.QuitUnconfirmed, signals: 1},
		{mode: "claim won too late", code: delivery.ProfileBusy, signals: 1, claims: 1},
		{mode: "reused PID", code: delivery.DesktopUnconfirmed},
		{mode: "PID reused before the signal", code: delivery.DesktopChanged},
		{mode: "marker replaced before the signal", code: delivery.DesktopChanged},
		{mode: "replacement by maintenance", code: delivery.OperationPending},
		{mode: "marker without a boot time", code: delivery.DesktopUnconfirmed},
		{mode: "marker of another boot", code: delivery.DesktopUnconfirmed},
		{mode: "unknown boot time", code: delivery.DesktopUnconfirmed},
		{mode: "boot time within the tolerance", signals: 1, claims: 1},
		{mode: "another executable", code: delivery.DesktopUnconfirmed},
		{mode: "executable beside the application", code: delivery.DesktopUnconfirmed},
		{mode: "another boot before the signal", code: delivery.DesktopChanged},
		{mode: "another executable before the signal", code: delivery.DesktopChanged},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newHome(t)
			if tc.mode == "earlier receipt" {
				requireBindingSetup(t, os.WriteFile(f.state+"/last-quit.json", quitOf(time.Now().Add(-time.Hour), true), 0600))
			}
			real, _ := new(verification.Extractions).Booted()
			switch tc.mode {
			case "marker without a boot time":
				f.boot = "null"
			case "marker of another boot":
				f.boot = strconv.FormatInt(real-6_000, 10)
			case "boot time within the tolerance":
				f.boot = strconv.FormatInt(real-5_000, 10)
			}
			pid := f.desktop(t, tc.mode)
			ask := quitOnce(2 * time.Second)
			switch tc.mode {
			case "reused PID":
				f.mark(t, pid, "Mon Jan  5 10:00:00 2026")
			case "unknown boot time":
				f.s.booted = func() (int64, bool) { return 0, false }
			case "another boot before the signal":
				asked := 0
				f.s.booted = func() (int64, bool) { asked++; return real + int64(asked-1)*60_000, true }
			case "another executable":
				// What the kernel says of the child: the test itself.
				f.s.image = install.Processes{}.Resolve
			case "executable beside the application":
				f.s.image = func(context.Context, int) (string, error) { return f.app + ".old/Contents/MacOS/Farol", nil }
			case "another executable before the signal":
				image, asked := f.s.image, 0
				f.s.image = func(ctx context.Context, pid int) (string, error) {
					if asked++; asked > 1 {
						return "/bin/sleep", nil
					}
					return image(ctx, pid)
				}
			case "exit seen too late":
				// The second look at the process outlasts the whole Quit.
				open, opened := f.s.open, 0
				f.s.open = func(pid int) (client.UpdaterProbe, error) {
					if opened++; opened == 2 {
						time.Sleep(3 * time.Second)
					}
					return open(pid)
				}
			case "claim won too late":
				claim := f.s.claim
				f.s.claim = func(ctx context.Context, computer string) (ProfileClaim, error) {
					time.Sleep(3 * time.Second)
					return claim(ctx, computer)
				}
			case "replacement by maintenance":
				requireBindingSetup(t, os.WriteFile(f.state+"/installed-replacement.pending", []byte("original"), 0600))
			case "PID reused before the signal":
				open := f.s.open
				f.s.open = func(pid int) (client.UpdaterProbe, error) {
					p, err := open(pid)
					return &reusedProbe{UpdaterProbe: p}, err
				}
			case "marker replaced before the signal":
				ask = func(ctx context.Context, at client.ClosedSite) (time.Time, error) {
					if _, err := at.Desktop(ctx); err != nil {
						return time.Time{}, err
					}
					f.mark(t, pid, "Mon Jan  5 10:00:00 2026")
					_, err := at.Quit(ctx, time.Now().Add(time.Second), func() bool { return true })
					return time.Time{}, err
				}
			}
			before := f.tree(t)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			entered := false
			err := f.local(ctx, ask, func(active context.Context, o *LocalOwners) error {
				entered = true
				_, err := o.ObserveOffline(active, release.HelperSelfIdentity{})
				return err
			})
			if codeOf(err) != tc.code || (err == nil) != (tc.code == "") || entered != (tc.code == "") {
				t.Fatalf("%v (%s), entered %v", err, codeOf(err), entered)
			}
			if f.signals != tc.signals || f.claims != tc.claims || f.claim.closed != tc.claims {
				t.Fatal("signals", f.signals, "claims", f.claims, "given back", f.claim.closed)
			}
			alive := unix.Kill(pid, 0) == nil
			if tc.signals == 0 && !alive {
				t.Fatal("the desktop did not survive a refusal")
			}
			if tc.signals == 0 && tc.mode != "marker replaced before the signal" {
				if after := f.tree(t); !equalTrees(before, after) {
					t.Fatal("a refusal changed the home")
				}
			}
		})
	}
}

// reusedProbe answers for the original process once, and then for the next one
// with its number.
type reusedProbe struct {
	client.UpdaterProbe
	seen int
}

func (p *reusedProbe) Observe(ctx context.Context, until time.Time) (client.ProcessObservation, error) {
	got, err := p.UpdaterProbe.Observe(ctx, until)
	if p.seen++; p.seen > 1 && got.Presence == client.ProcessPresent {
		got.Start = "Mon Jan  5 10:00:00 2026"
	}
	return got, err
}

func equalTrees(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, data := range a {
		if other, ok := b[path]; !ok || other != data {
			return false
		}
	}
	return true
}

func TestSiteLeavesAClosedDesktopAlone(t *testing.T) {
	f := newHome(t)
	ended := exec.Command(os.Args[0], "-test.run=^$")
	requireBindingSetup(t, ended.Run())
	requireBindingSetup(t, os.WriteFile(f.marker, markerOf(ended.Process.Pid, "Mon Jan  5 10:00:00 2026", thisBoot(), time.Date(2026, 1, 5, 10, 0, 5, 0, time.UTC)), 0600))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// The marker names a process that is gone.
	err := f.local(ctx, quitOnce(time.Second), func(context.Context, *LocalOwners) error { t.Error("entered"); return nil })
	if codeOf(err) != delivery.DesktopUnconfirmed || f.signals != 0 || f.claims != 0 {
		t.Fatal(err, f.signals, f.claims)
	}
	requireBindingSetup(t, closeDesktop(f.state, "normal"))
	entered := false
	if err := f.local(ctx, quitOnce(time.Second), func(active context.Context, o *LocalOwners) error {
		entered = true
		_, err := o.ObserveOffline(active, release.HelperSelfIdentity{})
		return err
	}); err != nil || !entered || f.signals != 0 {
		t.Fatal(err, entered, f.signals)
	}
}

// Everything that the command had seen is looked at again under the lease, and
// profile.json once more under the claim.
func TestSiteRefusesWhatWasReplaced(t *testing.T) {
	record := func(name string) func(*testing.T, *homeFixture) {
		return func(t *testing.T, f *homeFixture) {
			requireBindingSetup(t, os.WriteFile(filepath.Join(f.updates, name), []byte("original"), 0600))
		}
	}
	binding := func(t *testing.T, f *homeFixture) {
		path := f.state + "/go-core/profile.json"
		requireBindingSetup(t, errors.Join(os.WriteFile(path+".new", []byte(bindingV2), 0600), os.Rename(path+".new", path)))
	}
	// It stands beside the original slot and a clean receipt, and nobody owns it.
	replacement := func(t *testing.T, f *homeFixture) {
		requireBindingSetup(t, os.WriteFile(f.state+"/installed-replacement.pending", []byte("original"), 0600))
	}
	source := func(t *testing.T, f *homeFixture) {
		requireBindingSetup(t, os.WriteFile(f.app+"/Contents/added", []byte("x"), 0600))
	}
	for _, tc := range []struct {
		name   string
		at     string
		change func(*testing.T, *homeFixture)
		code   delivery.Code
		claims int
	}{
		{"source", "first", source, delivery.SourceChanged, 0},
		{"source", "under the lease", source, delivery.SourceChanged, 0},
		{"ready record", "under the lease", record("ready.json"), delivery.OperationPending, 0},
		{"download record", "under the lease", record("download-pending.json"), delivery.OperationPending, 0},
		{"replacement by maintenance", "under the lease", replacement, delivery.OperationPending, 0},
		{"profile.json", "under the lease", binding, delivery.ProfileChanged, 0},
		{"profile.json", "under the claim", binding, delivery.ProfileChanged, 1},
	} {
		t.Run(tc.name+" "+tc.at, func(t *testing.T) {
			f := newHome(t)
			ask, claim := quitOnce(time.Second), f.s.claim
			switch tc.at {
			case "first":
				tc.change(t, f)
			case "under the lease":
				ask = func(ctx context.Context, at client.ClosedSite) (time.Time, error) {
					tc.change(t, f)
					return quitOnce(time.Second)(ctx, at)
				}
			case "under the claim":
				f.s.claim = func(ctx context.Context, computer string) (ProfileClaim, error) {
					tc.change(t, f)
					return claim(ctx, computer)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			err := f.local(ctx, ask, func(context.Context, *LocalOwners) error { t.Error("entered"); return nil })
			if codeOf(err) != tc.code || f.signals != 0 || f.claims != tc.claims {
				t.Fatal(err, codeOf(err), f.signals, f.claims)
			}
		})
	}
}

// The same check runs under every claim, before the first write.
func TestReplacementUnderTheClaimsIsNotVacant(t *testing.T) {
	f := newHome(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	entered := false
	if err := f.local(ctx, quitOnce(time.Second), func(active context.Context, o *LocalOwners) error {
		entered = true
		if err := o.CheckVacant(active, f.updates, f.app); err != nil {
			return err
		}
		requireBindingSetup(t, os.WriteFile(f.state+"/installed-replacement.pending", []byte("original"), 0600))
		if o.CheckVacant(active, f.updates, f.app) == nil {
			t.Error("the replacement was accepted")
		}
		return nil
	}); err != nil || !entered {
		t.Fatal(err, entered)
	}
}

// Another installation that appears under the claims stops the command before it
// saves anything, and before the helper starts.
func TestAnotherInstallationUnderTheClaims(t *testing.T) {
	f := newHome(t)
	other := f.home + "/shared.app"
	f.alone = func() error { _, err := locate(f.home, other); return err }
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	started := false
	err := f.local(ctx, quitOnce(time.Second), func(active context.Context, o *LocalOwners) error {
		lease, err := o.LeaseIdentity(active)
		requireBindingSetup(t, err)
		requireBindingSetup(t, os.Mkdir(other, 0700))
		parent, err := os.Open(f.home + "/recovery")
		requireBindingSetup(t, err)
		defer parent.Close()
		saved := o.WithPreservation(active, parent, strings.Repeat("3", 32), func(*Backup) error { t.Error("reached the backup"); return nil })
		if codeOf(saved) != delivery.SlotAmbiguous {
			t.Error(saved)
		}
		x := localExchange{owners: o, start: func(context.Context, release.Build, []*os.File) (release.HelperSelfIdentity, error) {
			started = true
			return release.HelperSelfIdentity{}, errors.New("started")
		}}
		sent := x.Exchange(active, []byte("apply"), lease, release.Build{}, func(context.Context) error { return nil },
			func(context.Context, release.HelperSelfIdentity) error { return nil },
			func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) { return nil, nil })
		if codeOf(sent) != delivery.SlotAmbiguous {
			t.Error(sent)
		}
		return saved
	})
	if names, e := os.ReadDir(f.home + "/recovery"); err == nil || started || e != nil || len(names) != 0 {
		t.Fatal(err, started, names, e)
	}
}

// An exclusion that may stand without an owner makes the command unknown. One
// that another holds, or that was completely undone, is a refusal.
func TestDrainThatNobodyCanAccountFor(t *testing.T) {
	doubtful := failure.New(failure.Unknown, "EXECUTION_FENCE_UNCONFIRMED")
	held := failure.New(failure.Refused, "EXECUTION_FENCE_MUTATION_HELD")
	for _, tc := range []struct {
		name         string
		take, close  error
		unknown, run bool
		code         delivery.Code
	}{
		{name: "held by another", take: held, code: delivery.WorkPending},
		{name: "undone", take: errors.Join(held, os.ErrPermission), code: delivery.WorkPending},
		{name: "published and not verified", take: errors.Join(held, doubtful), unknown: true},
		{name: "not removed", close: errors.Join(held, doubtful), unknown: true, run: true},
		{name: "removed after a failed check", close: held, run: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHome(t)
			f.session = updater.RequestClosedUpdate()
			f.s.drain = func(context.Context, string, func() error) (ComputerDrain, error) {
				if tc.take != nil {
					return nil, tc.take
				}
				return &unclosedDrain{preservationDrain{path: f.mutation()}, tc.close}, nil
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			ran := false
			err := f.local(ctx, quitOnce(time.Second), func(context.Context, *LocalOwners) error { ran = true; return nil })
			if err == nil || codeOf(err) != tc.code || f.session.Unsettled() != tc.unknown || ran != tc.run {
				t.Fatal(err, codeOf(err), f.session.Unsettled(), ran)
			}
		})
	}
}

type unclosedDrain struct {
	preservationDrain
	err error
}

func (d *unclosedDrain) Close() error { return errors.Join(d.preservationDrain.Close(), d.err) }

func TestTwoCommandsAtOnce(t *testing.T) {
	f := newHome(t)
	pid := f.desktop(t, "normal")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	second := openHome(f.home)
	refused := func() {
		t.Helper()
		err := second.local(ctx, func(context.Context, client.ClosedSite) (time.Time, error) {
			t.Error("prepared twice")
			return time.Time{}, nil
		}, func(context.Context, *LocalOwners) error { t.Error("entered twice"); return nil })
		if codeOf(err) != delivery.PromotionBusy {
			t.Fatal(err)
		}
	}
	if err := f.local(ctx, func(active context.Context, at client.ClosedSite) (time.Time, error) {
		refused()
		if unix.Kill(pid, 0) != nil {
			t.Error("the second command closed the desktop")
		}
		until, err := quitOnce(5*time.Second)(active, at)
		refused()
		return until, err
	}, func(context.Context, *LocalOwners) error { refused(); return nil }); err != nil || f.signals != 1 || second.signals+second.claims != 0 {
		t.Fatal(err, f.signals, second.signals, second.claims)
	}
}

// The command is a child of this test that kills itself. What it leaves behind
// must let the next command in, or say why not. The Computer drain is not real
// here, so nothing of it is left: the integration test
// TestReleaseDrainOfAKilledCommandWaitsForAnOrdinaryStart has that. After the
// dispatch the helper owns the locks: TestOwnedSenderSurvivesInitiatorExit.
func TestKilledCommandLeavesNoClaim(t *testing.T) {
	const flag = "FAROL_TEST_KILLED_COMMAND"
	recoveryID := strings.Repeat("3", 32)
	if mode := os.Getenv(flag); mode != "" {
		f := openHome(os.Getenv("FAROL_TEST_HOME"))
		die := func(at string) {
			if at == mode {
				_ = unix.Kill(os.Getpid(), unix.SIGKILL)
				select {}
			}
		}
		claim := f.s.claim
		f.s.claim = func(ctx context.Context, computer string) (ProfileClaim, error) {
			die("between the Quit and the claim")
			return claim(ctx, computer)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := f.local(ctx, func(active context.Context, at client.ClosedSite) (time.Time, error) {
			die("before the Quit")
			return quitOnce(5*time.Second)(active, at)
		}, func(active context.Context, o *LocalOwners) error {
			parent, err := os.Open(f.home + "/recovery")
			if err != nil {
				return err
			}
			defer parent.Close()
			return o.WithPreservation(active, parent, recoveryID, func(b *Backup) error {
				proof, err := o.ObserveOffline(active, release.HelperSelfIdentity{})
				if err != nil {
					return err
				}
				if err := b.Preserve(active, f.updates, f.app, bundleBuild, proof); err != nil {
					return err
				}
				die("after the preservation")
				return errors.New("alive")
			})
		})
		t.Fatal("not killed", err)
	}
	for mode, signals := range map[string]int{"before the Quit": 1, "between the Quit and the claim": 0, "after the preservation": 0} {
		t.Run(mode, func(t *testing.T) {
			f := newHome(t)
			pid := f.desktop(t, "normal")
			before := f.tree(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestKilledCommandLeavesNoClaim$")
			cmd.Env = append(os.Environ(), flag+"="+mode, "FAROL_TEST_HOME="+f.home)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != -1 {
				t.Fatal("not killed", err, string(out))
			}
			after := f.tree(t)
			var changed []string
			for path := range after {
				if before[path] != after[path] {
					changed = append(changed, strings.TrimPrefix(path, f.state+"/"))
				}
			}
			slices.Sort(changed)
			_, open := after[f.marker]
			pair := f.home + "/recovery/" + updater.PairPrefix + recoveryID
			receipts := []string{"last-closed.json", "last-quit.json"}
			switch mode {
			case "before the Quit":
				if !equalTrees(before, after) || unix.Kill(pid, 0) != nil {
					t.Fatal("changed", changed)
				}
			case "between the Quit and the claim":
				if open || !slices.Equal(changed, receipts) {
					t.Fatal("changed", changed, open)
				}
			default:
				// The saved pair is complete, and the installation is as it was.
				if open || after[pair+"/profile/farol-state/config.json"] != `{"enabled":true}` {
					t.Fatal("no saved pair", changed, open)
				}
				changed = slices.DeleteFunc(changed, func(path string) bool { return strings.HasPrefix(path, f.home+"/recovery/") })
				if !slices.Equal(changed, receipts) {
					t.Fatal("changed", changed)
				}
			}
			// The next command goes the whole way to the claims.
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			entered := false
			if err := f.local(ctx, quitOnce(5*time.Second), func(active context.Context, o *LocalOwners) error {
				entered = true
				_, err := o.ObserveOffline(active, release.HelperSelfIdentity{})
				return err
			}); err != nil || !entered || f.signals != signals {
				t.Fatal(err, entered, f.signals)
			}
		})
	}
}
