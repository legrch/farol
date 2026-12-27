//go:build darwin || linux

package updater

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/profile"
)

// The rows of tests/fixtures/closed-update-parity.json that leave an update
// record behind, against the real vacancy check over disposable directories.
// The delivery package's parity test doubles this check. No installed slot or
// profile is opened, and this is not native macOS evidence.
func TestClosedUpdateParityRecordsRefuseVacancy(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/closed-update-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Rows []struct {
			ID   string
			Seed []string
		}
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	seeded := 0
	for _, row := range table.Rows {
		if len(row.Seed) == 0 {
			continue
		}
		seeded++
		t.Run(row.ID, func(t *testing.T) {
			state, update, applications := vacantDirectories(t)
			if err := checkVacant(context.Background(), state, update, applications); err != nil {
				t.Fatal(err)
			}
			for _, name := range row.Seed {
				if err := os.WriteFile(filepath.Join(update.Name(), name), []byte("original"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if checkVacant(context.Background(), state, update, applications) == nil {
				t.Fatal("record accepted")
			}
			for _, name := range row.Seed {
				if data, err := os.ReadFile(filepath.Join(update.Name(), name)); err != nil || string(data) != "original" {
					t.Fatal("record changed", err)
				}
			}
		})
	}
	if seeded != 5 {
		t.Fatal("rows with a record left behind", seeded)
	}
}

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

// thisBoot is the start of this machine, as the desktop writes it.
func thisBoot() string {
	at, _ := new(verification.Extractions).Booted()
	return strconv.FormatInt(at, 10)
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
