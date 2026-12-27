//go:build darwin || linux

package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
)

// The launch tests run Launch over real records on disk and over a real child: a
// link to this test binary in a temporary folder, which TestMain turns into the
// helper that the file "mode" beside it names. The image, the slot, the account
// and the launcher are doubles, and nothing installed is touched.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == liveMode {
		os.Exit(scriptedHelper(filepath.Dir(os.Args[0])))
	}
	if len(os.Args) == 3 && os.Args[1] == "launch-and-exit" {
		os.Exit(launchAndExit(os.Args[2]))
	}
	os.Exit(m.Run())
}

const helperLife = 20 * time.Second

// put writes a file whole, so that the test never reads half of one.
func put(dir, name string, data []byte) {
	_ = os.WriteFile(filepath.Join(dir, name+".part"), data, 0o600)
	_ = os.Rename(filepath.Join(dir, name+".part"), filepath.Join(dir, name))
}

func until(dir, name string) {
	for end := time.Now().Add(helperLife); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return
		}
	}
}

func scriptedHelper(dir string) int {
	mode, _ := os.ReadFile(filepath.Join(dir, "mode"))
	put(dir, "started-"+strconv.Itoa(os.Getpid()), nil)
	defer put(dir, "ended", nil)
	if string(mode) == "leaves" {
		return 0
	}
	session, _ := unix.Getsid(0)
	var open []string
	for fd := range 32 {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFIFO {
			open = append(open, strconv.Itoa(fd))
		}
	}
	put(dir, "facts", fmt.Appendf(nil, "%t %s %s", session == os.Getpid(), strings.Join(open, ","), strings.Join(slices.Sorted(slices.Values(os.Environ())), ",")))
	in, out := os.NewFile(3, "request"), os.NewFile(4, "ack")
	request, err := io.ReadAll(in)
	put(dir, "request", request)
	if err != nil || len(request) == 0 {
		return 0
	}
	ctx := context.Background()
	bound, err := protocolapp.Binder{Parser: inputapp.NewRequests(input.JSONDecoder{}), Codec: protocol.JSONCodec{}}.Bind(ctx, request)
	if err != nil {
		return 21
	}
	parsed, _ := bound.Request(ctx)
	waiting, err := bound.BuildHandoff(ctx, protocolapp.WaitingForExit, nil)
	code := "process_identity"
	refused, refusedErr := bound.BuildHandoff(ctx, protocolapp.Refused, &code)
	if err != nil || refusedErr != nil {
		return 22
	}
	line := func(code, id string) {
		fmt.Printf("{\"phase\": \"refused\", \"error\": \"%s\", \"operationId\": \"%s\"}\n", code, id)
	}
	switch string(mode) {
	case "ready":
		_, _ = out.Write(waiting)
		_ = out.Close()
		until(dir, "end")
	case "silent":
		until(dir, "end")
	case "nothing":
	case "partial":
		_, _ = out.Write(waiting[:len(waiting)/2])
	case "trailing":
		_, _ = out.Write(append(waiting, waiting...))
	case "no end":
		_, _ = out.Write(waiting)
		until(dir, "end")
	case "other operation":
		_, _ = out.Write(bytes.Replace(waiting, []byte(parsed.OperationID), []byte(strings.Repeat("9", 32)), 1))
	case "refused":
		_, _ = out.Write(refused)
		_ = out.Close()
		put(dir, "helper.log.jsonl", nil)
		line(code, parsed.OperationID)
		return 70
	case "refused and stays":
		_, _ = out.Write(refused)
		_ = out.Close()
		until(dir, "end")
	case "refused with another exit":
		_, _ = out.Write(refused)
		_ = out.Close()
		line(code, parsed.OperationID)
		return 79
	case "refused with another reason":
		_, _ = out.Write(refused)
		_ = out.Close()
		line("target_tree", parsed.OperationID)
		return 70
	case "refused by a signal":
		_, _ = out.Write(refused)
		_ = out.Close()
		line(code, parsed.OperationID)
		_ = unix.Kill(os.Getpid(), unix.SIGKILL)
		time.Sleep(time.Second)
	default:
		return 23
	}
	return 0
}

// scriptedImage is the link to the test binary.
type scriptedImage struct {
	path      string
	uses      int
	changed   func(use int) bool
	closed    bool
	afterwork func() error
}

func (i *scriptedImage) WithExecutable(_ context.Context, _ release.Build, fn func(string) error) error {
	i.uses++
	if i.closed || i.changed != nil && i.changed(i.uses) {
		return errors.New("changed")
	}
	if err := fn(i.path); err != nil {
		return err
	}
	if i.uses == 1 && i.afterwork != nil {
		return i.afterwork()
	}
	return nil
}

func (i *scriptedImage) Close() error { i.closed = true; return nil }

const measuredStart = "Sat Dec 27 10:11:12 2026"

type scriptedProbe struct{ start string }

func (p scriptedProbe) Observe(context.Context, time.Time) (client.ProcessObservation, error) {
	if p.start == "" {
		return client.ProcessObservation{Presence: client.ProcessUnknown}, errors.New("unmeasured")
	}
	return client.ProcessObservation{Presence: client.ProcessPresent, Start: p.start}, nil
}
func (scriptedProbe) Join() error { return nil }

// watchedRecords stops before the numbered write of the ready record: 1 is the
// dispatch, 2 the process ID and 3 the process start.
type watchedRecords struct {
	repo.SettlementRecords
	writes int
	before map[int]func()
	fail   int
}

func (r *watchedRecords) Keep(root string, kept settled.Kept, expected string) (string, error) {
	r.writes++
	if hook := r.before[r.writes]; hook != nil {
		hook()
	}
	digest, err := r.SettlementRecords.Keep(root, kept, expected)
	if r.writes == r.fail {
		return "", errors.New("the answer was lost")
	}
	return digest, err
}

type launchFixture struct {
	t         *testing.T
	dir       string
	disk      *deliveryrepo.Repo
	records   *watchedRecords
	image     *scriptedImage
	selected  delivery.Image
	service   *service.Service
	command   service.LaunchCommand
	operation release.Operation
	probe     func(int) (startProbe, error)
	open      func() error
	retain    func()
	available bool
	home      string
	source    bool
	starts    atomic.Int32
}

func (f *launchFixture) Home(context.Context) (string, error) {
	if f.home == "" {
		return "", errors.New("no account")
	}
	return f.home, nil
}
func (f *launchFixture) Available() bool { return f.available }
func (f *launchFixture) Retain(_ context.Context, r release.HelperRequest, helper release.HelperSelfIdentity) error {
	kept, _, err := f.disk.Ready(f.command.Root)
	if err != nil || kept.Helper == nil || kept.Helper.PID != helper.PID || kept.Helper.ProcessStart != helper.ProcessStart || r.OperationID != f.operation.ID {
		f.t.Error("retained before both records were durable", err)
	}
	if f.retain != nil {
		f.retain()
	}
	if !f.available {
		return errors.New("the launcher left")
	}
	return nil
}
func (f *launchFixture) Holds(_ context.Context, path string, build release.Build) (bool, error) {
	if path == f.command.Slot {
		return f.source && build == f.operation.Source, nil
	}
	return path == filepath.Join(f.command.Root, f.operation.ID, settled.Copy) && build == f.operation.Target, nil
}
func (f *launchFixture) Self(context.Context) (delivery.Producer, error) { panic("not a download") }
func (f *launchFixture) Ended(context.Context, int64, int64) bool        { return false }
func (f *launchFixture) Booted() (int64, bool)                           { return 0, false }
func (f *launchFixture) Gone(_ context.Context, pid int64) bool {
	return errors.Is(unix.Kill(int(pid), 0), unix.ESRCH)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Select takes the image of the running build, which every launch names anew.
func (f *launchFixture) Select(image delivery.Image) { f.selected = image }

func newLaunchFixture(t *testing.T, mode string) *launchFixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	root := filepath.Join(dir, "profile", "installed-updates")
	must(t, os.MkdirAll(root, 0o700))
	x := func(c string, n int) string { return strings.Repeat(c, n) }
	f := &launchFixture{t: t, dir: dir, disk: deliveryrepo.New(), available: true, home: "/Users/fixture", source: true,
		operation: release.Operation{ID: x("7", 32),
			Source: release.Build{Version: "0.5.34", BuildID: x("1", 64), Digest: x("f", 64)},
			Target: release.Build{Version: "0.5.35", BuildID: x("a", 64), Digest: x("d", 64)}}}
	op := f.operation
	m := selection.Manifest{Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: "stable", Product: "Farol", BundleID: "io.github.legrch.farol",
		Version: op.Target.Version, BuildVersion: "90", SourceCommit: x("a", 40), SourceTreeDigest: x("a", 64), BuildID: op.Target.BuildID,
		ArtifactSha256: op.Target.Digest, ArchiveSha256: x("e", 64), ArchiveName: "Farol-0.5.35-darwin-arm64.zip", ArchiveSize: 10, Platform: "darwin", Arch: "arm64", Signing: "unsigned"}
	folder := x("5", 32)
	must(t, os.Mkdir(filepath.Join(root, delivery.FolderPrefix+folder), 0o700))
	digest, err := f.disk.Offer(root, delivery.Ready{Handle: filepath.Join(root, "archive.zip"), ID: folder, Manifest: m})
	must(t, err)
	_, err = f.disk.Allocate(t.Context(), root, op, true, func() bool { return true })
	must(t, err)
	must(t, os.Mkdir(filepath.Join(root, op.ID, settled.Copy), 0o700))
	found, err := f.disk.Look(filepath.Join(root, op.ID), settled.Copy)
	must(t, err)
	kept, _, err := f.disk.Ready(root)
	must(t, err)
	kept.Preparation, kept.Staged = &op, &found.Identity
	digest, err = f.disk.Keep(root, *kept, digest)
	must(t, err)
	f.records = &watchedRecords{SettlementRecords: f.disk, before: map[int]func(){}}
	f.image = &scriptedImage{path: filepath.Join(dir, "helper")}
	self, err := os.Executable()
	must(t, err)
	must(t, os.Symlink(self, f.image.path))
	must(t, os.WriteFile(filepath.Join(dir, "mode"), []byte(mode), 0o600))
	f.command = service.LaunchCommand{
		UnprepareCommand: service.UnprepareCommand{Root: root, Slot: "/Applications/Farol.app", Version: op.Source.Version, BuildID: op.Source.BuildID, OperationID: op.ID, Record: digest},
		Image:            delivery.Image{App: "/images/Farol.app", Digest: op.Source.Digest},
		Desktop:          release.HelperSelfIdentity{PID: 4321, ProcessStart: "Sat Dec 27 09:00:00 2026"}, Until: time.Now().Add(10 * time.Second),
	}
	f.probe = func(int) (startProbe, error) { return scriptedProbe{measuredStart}, nil }
	f.service = f.newService()
	t.Cleanup(f.finish)
	return f
}

func (f *launchFixture) newService() *service.Service {
	return service.New(service.Dependencies{Records: f.disk, Updates: f.records, Folders: f.disk, Processes: f, Slot: f, Clock: Clock{}, ID: f.disk.ID, Image: f,
		Live: service.Live{Process: f.process, Encode: input.EncodeLive, Account: f, Lifetime: f, Clock: Clock{},
			Protocols: protocolapp.Binder{Parser: inputapp.NewRequests(input.JSONDecoder{}), Codec: protocol.JSONCodec{}}}})
}

func (f *launchFixture) process() client.LiveProcess {
	p := NewLiveProcess(nil)
	p.state.probe = f.probe
	p.state.open = func(_ context.Context, running release.Build) (liveImage, error) {
		if running != f.operation.Source {
			f.t.Error("image of another build")
		}
		if f.selected != f.command.Image {
			f.t.Error("the helper is not of the captured image")
		}
		if f.open != nil {
			if err := f.open(); err != nil {
				return nil, err
			}
		}
		return f.image, nil
	}
	return p
}

// finish lets a waiting helper end and proves that it did so on its own.
func (f *launchFixture) finish() {
	put(f.dir, "end", nil)
	for _, pid := range f.children() {
		for end := time.Now().Add(5 * time.Second); !f.Gone(context.Background(), int64(pid)); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				f.t.Errorf("helper %d was left", pid)
				break
			}
		}
	}
}

func (f *launchFixture) children() (pids []int) {
	names, _ := filepath.Glob(filepath.Join(f.dir, "started-*"))
	for _, name := range names {
		if pid, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(name), "started-")); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// request is what the helper read up to the end of its channel.
func (f *launchFixture) request() string {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if data, err := os.ReadFile(filepath.Join(f.dir, "request")); err == nil {
			return string(data)
		}
	}
	f.t.Fatal("the helper never reached the end of its request")
	return ""
}

func (f *launchFixture) launch(ctx context.Context) service.LaunchResult {
	f.t.Helper()
	result, err := f.service.Launch(ctx, f.command)
	if err != nil || result == nil {
		f.t.Fatal(result, err)
	}
	return *result
}

func (f *launchFixture) ready() settled.Kept {
	f.t.Helper()
	kept, _, err := f.disk.Ready(f.command.Root)
	if err != nil || kept == nil {
		f.t.Fatal(kept, err)
	}
	return *kept
}

// again repeats the command, and with the present record too: no outcome allows a
// second start.
func (f *launchFixture) again() {
	f.t.Helper()
	before, uses := f.children(), f.image.uses
	f.command.Until = time.Now().Add(5 * time.Second)
	_, record, _ := f.disk.Ready(f.command.Root)
	for _, digest := range []string{f.command.Record, record.Digest} {
		f.command.Record = digest
		if got := f.launch(context.Background()); got.Outcome != service.Unknown {
			f.t.Errorf("a repeated launch gave %+v", got)
		}
	}
	if len(f.children()) != len(before) || f.image.uses != uses {
		f.t.Error("a repeated launch started a helper")
	}
}

func TestLaunchHandsTheRequestToOneIndependentHelper(t *testing.T) {
	for _, tc := range []struct {
		name, presentation string
		quit               bool
	}{{"restart", "", false}, {"restart aside", "sidecar-only", false}, {"quit", "", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLaunchFixture(t, "ready")
			f.command.Quit, f.command.Presentation = tc.quit, tc.presentation
			ctx, cancel := context.WithCancel(t.Context())
			if got := f.launch(ctx); got != (service.LaunchResult{Outcome: service.Accepted}) {
				t.Fatalf("%+v", got)
			}
			cancel()
			kept := f.ready()
			parsed, err := (input.JSONDecoder{}).Decode([]byte(f.request()))
			if err != nil || parsed.PID != 4321 || parsed.ProcessStart != "Sat Dec 27 09:00:00 2026" || parsed.Relaunch == tc.quit || parsed.WaitSeconds != 120 ||
				(parsed.RelaunchPresentation != nil) != (tc.presentation != "") || *parsed.InstallLocation != "shared" || parsed.Home != f.home ||
				parsed.StagedIdentity.Inode != kept.Staged.Inode || parsed.StagedBirth != kept.Staged.Birth {
				t.Fatalf("%+v %v", parsed, err)
			}
			pids := f.children()
			if len(pids) != 1 || kept.Operation == nil || *kept.Operation != f.operation || kept.Preparation != nil ||
				kept.Helper == nil || kept.Helper.PID != int64(pids[0]) || kept.Helper.ProcessStart != measuredStart {
				t.Fatalf("%v %+v", pids, kept)
			}
			facts, _ := os.ReadFile(filepath.Join(f.dir, "facts"))
			want := "true 1,3,4 LANG=C.UTF-8,PATH=/usr/bin:/bin"
			// macOS adds this one to every process that links CoreFoundation.
			if text, _, _ := strings.Cut(string(facts), ",__CF"); text != want {
				t.Errorf("helper has %q, want %q", facts, want)
			}
			// The caller is gone and the image released, and the helper goes on.
			if !f.image.closed || f.Gone(t.Context(), int64(pids[0])) {
				t.Error("the helper did not outlive its launch")
			}
			f.again()
		})
	}
}

// Each disturbance strikes at each stopping point before the first byte.
func TestLaunchSendsNothingAfterADisturbance(t *testing.T) {
	points := []string{"before the start", "before the first record", "before the measurement", "between the records", "after the records"}
	for at, point := range points {
		for _, disturbance := range []string{"cancelled", "deadline", "record", "staged", "journal", "damaged restore", "restore", "root", "profile"} {
			t.Run(point+"/"+disturbance, func(t *testing.T) {
				f := newLaunchFixture(t, "ready")
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				root := f.command.Root
				folder := filepath.Join(root, f.operation.ID)
				struck := false
				var foreign string
				strike := func() {
					struck = true
					switch disturbance {
					case "cancelled":
						cancel()
					case "deadline":
						time.Sleep(time.Until(f.command.Until) + 5*time.Millisecond)
					case "record":
						kept, record, err := f.disk.Ready(root)
						must(t, err)
						kept.Handle += "-other"
						foreign, err = f.disk.Keep(root, *kept, record.Digest)
						must(t, err)
					case "staged":
						must(t, os.Rename(filepath.Join(folder, settled.Copy), filepath.Join(f.dir, "aside")))
						must(t, os.Mkdir(filepath.Join(folder, settled.Copy), 0o700))
					case "journal":
						must(t, os.WriteFile(filepath.Join(folder, "journal.json"), []byte("{}"), 0o600))
					case "restore":
						is := func(b release.Build) map[string]string {
							return map[string]string{"digest": b.Digest, "version": b.Version, "buildId": b.BuildID}
						}
						data, err := json.Marshal(map[string]any{"schema": "farol.update-restore-intent/1", "action": "recover", "priorPhase": "verified",
							"operation": map[string]any{"operationId": f.operation.ID, "source": is(f.operation.Source), "target": is(f.operation.Target)}})
						must(t, err)
						must(t, os.WriteFile(filepath.Join(root, "restore-pending.json"), data, 0o600))
						if pending, err := f.disk.Restore(root); err != nil || pending == nil {
							t.Error("not a valid restore record", err)
						}
					case "damaged restore":
						must(t, os.WriteFile(filepath.Join(root, "restore-pending.json"), []byte("null"), 0o600))
					case "profile":
						// The folder of the updates itself stays the same.
						profile := filepath.Dir(root)
						must(t, os.Rename(profile, profile+".aside"))
						must(t, os.Mkdir(profile, 0o700))
						must(t, os.Rename(filepath.Join(profile+".aside", filepath.Base(root)), root))
					case "root":
						must(t, os.Rename(root, root+".aside"))
						must(t, os.Mkdir(root, 0o700))
					}
				}
				if disturbance == "deadline" {
					f.command.Until = time.Now().Add(700 * time.Millisecond)
				}
				switch at {
				case 0:
					f.open = func() error { strike(); return nil }
				case 1:
					f.image.afterwork = func() error { strike(); return nil }
				case 2:
					f.probe = func(int) (startProbe, error) { strike(); return scriptedProbe{measuredStart}, nil }
				case 3:
					f.records.before[3] = strike
				case 4:
					f.retain = strike
				}
				got := f.launch(ctx)
				if !struck {
					t.Fatal("the disturbance never came")
				}
				if disturbance == "root" {
					// Let the fixture look at the records that this launch had.
					must(t, os.RemoveAll(root))
					must(t, os.Rename(root+".aside", root))
				}
				if at == 0 {
					if len(f.children()) != 0 {
						t.Error("a helper was started")
					}
					if reason := map[string]string{"cancelled": "quit_effect_not_allowed", "deadline": "quit_deadline_expired"}[disturbance]; reason != "" {
						kept := f.ready()
						if got.Outcome != service.Blocked || got.Code != settled.HelperNotStarted || got.Reason != reason || kept.Operation != nil || kept.Preparation != nil {
							t.Fatalf("%+v %+v", got, kept)
						}
						f.again()
						return
					}
				} else if f.request() != "" || len(f.children()) != 1 {
					t.Error("the helper got a request")
				}
				if got.Outcome != service.Unknown || got.Record != "" {
					t.Fatalf("%+v", got)
				}
				kept, record, err := f.disk.Ready(root)
				must(t, err)
				if foreign != "" && record.Digest != foreign {
					t.Error("another record was written over")
				}
				if kept.Operation == nil {
					t.Error("the dispatch was taken back without a proof")
				}
				// A caller that leaves cannot keep the process ID off the disk.
				if named := kept.Helper != nil; named != (at > 1 || at == 1 && disturbance == "cancelled") {
					t.Errorf("helper recorded: %v", named)
				}
				f.again()
			})
		}
	}
}

// The helper runs, but its image did not stay the same while it started.
func TestLaunchNamesAHelperWhoseImageChanged(t *testing.T) {
	f := newLaunchFixture(t, "ready")
	f.image.afterwork = func() error { return errors.New("changed") }
	if got := f.launch(t.Context()); got.Outcome != service.Unknown || got.Code != settled.HandoffUnknown || f.request() != "" {
		t.Fatalf("%+v", got)
	}
	if kept, pids := f.ready(), f.children(); len(pids) != 1 || kept.Operation == nil || kept.Helper == nil || kept.Helper.PID != int64(pids[0]) || kept.Helper.ProcessStart != "" {
		t.Fatalf("%+v %v", kept.Helper, pids)
	}
	f.again()
}

// The launcher was there, but it did not confirm the helper.
func TestLaunchWithoutAConfirmedLifetimeStaysUnknown(t *testing.T) {
	f := newLaunchFixture(t, "ready")
	f.retain = func() { f.available = false }
	if got := f.launch(t.Context()); got.Outcome != service.Unknown || got.Code != settled.HandoffUnknown || f.request() != "" {
		t.Fatalf("%+v", got)
	}
	if kept := f.ready(); len(f.children()) != 1 || kept.Operation == nil || kept.Helper == nil || kept.Helper.ProcessStart != measuredStart {
		t.Fatalf("%+v", kept)
	}
	f.again()
}

func TestLaunchKeepsALostWriteUnknown(t *testing.T) {
	for write := 1; write <= 3; write++ {
		t.Run(strconv.Itoa(write), func(t *testing.T) {
			f := newLaunchFixture(t, "ready")
			f.records.fail = write
			if got := f.launch(t.Context()); got.Outcome != service.Unknown {
				t.Fatalf("%+v", got)
			}
			if write == 1 {
				if len(f.children()) != 0 {
					t.Error("started behind a lost dispatch")
				}
			} else if f.request() != "" {
				t.Error("sent behind a lost record")
			}
			f.again()
		})
	}
}

func TestLaunchWithdrawsOnlyWhatNeverStarted(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		edit         func(*launchFixture)
	}{
		{"no launcher", "helper_lifetime_unavailable", func(f *launchFixture) { f.available = false }},
		{"no account", "owner_home_invalid", func(f *launchFixture) { f.home = "" }},
		{"another place", "helper_preflight_failed", func(f *launchFixture) { f.open = func() error { return errors.New("no image") } }},
		{"changed image", "helper_preflight_failed", func(f *launchFixture) { f.image.changed = func(int) bool { return true } }},
		{"missing program", "helper_spawn_failed", func(f *launchFixture) { _ = os.Remove(f.image.path) }},
		{"forbidden program", "helper_spawn_failed", func(f *launchFixture) {
			_ = os.Remove(f.image.path)
			_ = os.WriteFile(f.image.path, []byte("no"), 0o600)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLaunchFixture(t, "ready")
			tc.edit(f)
			got := f.launch(t.Context())
			kept, record, err := f.disk.Ready(f.command.Root)
			must(t, err)
			if got.Outcome != service.Blocked || got.Code != settled.HelperNotStarted || got.Reason != tc.reason || got.Record != record.Digest ||
				kept.Operation != nil || kept.Preparation != nil || kept.Helper != nil || kept.Staged != nil {
				t.Fatalf("%+v %+v", got, kept)
			}
			if !f.disk.MatchingRefusal(f.command.Root, f.operation, tc.reason) {
				t.Error("the refusal was not written")
			}
			if _, err := os.Lstat(filepath.Join(f.command.Root, f.operation.ID, settled.Copy)); !os.IsNotExist(err) {
				t.Error("the copy stays", err)
			}
			f.again()
			if len(f.children()) != 0 {
				t.Error("a helper ran")
			}
		})
	}
}

// Start needs files and a pipe before it forks. This process may open no more, so
// it fails there, and nothing ran.
func TestAStartWithoutFilesNeverRan(t *testing.T) {
	var limit unix.Rlimit
	must(t, unix.Getrlimit(unix.RLIMIT_NOFILE, &limit))
	none := limit
	none.Cur = 0
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	must(t, unix.Setrlimit(unix.RLIMIT_NOFILE, &none))
	refused := cmd.Start()
	must(t, unix.Setrlimit(unix.RLIMIT_NOFILE, &limit))
	if refused == nil {
		_ = cmd.Wait()
		t.Fatal("started without files")
	}
	if never := neverRan(refused); cmd.Process != nil || never == nil || never.Reason != "helper_spawn_failed" || never.Code == nil || *never.Code != -int(unix.EMFILE) {
		t.Fatalf("%v %+v", refused, never)
	}
	for _, refused := range []error{os.NewSyscallError("pipe", unix.ENFILE), &os.PathError{Op: "fork/exec", Path: "farol", Err: unix.ENOENT}} {
		if neverRan(refused) == nil {
			t.Errorf("%v proves nothing", refused)
		}
	}
	for _, refused := range []error{&os.PathError{Op: "fork/exec", Path: "farol", Err: unix.EIO}, context.Canceled, exec.ErrNotFound} {
		if never := neverRan(refused); never != nil {
			t.Errorf("%v proves %+v", refused, never)
		}
	}
}

func TestLaunchStopsWithoutAnIntent(t *testing.T) {
	for name, edit := range map[string]func(*launchFixture){
		"slot of another build": func(f *launchFixture) { f.source = false },
		"stale record":          func(f *launchFixture) { f.command.Record = strings.Repeat("0", 64) },
		"other operation":       func(f *launchFixture) { f.command.OperationID = strings.Repeat("8", 32) },
		"no bound":              func(f *launchFixture) { f.command.Until = time.Time{} },
		"late":                  func(f *launchFixture) { f.command.Until = time.Now() },
		"no desktop":            func(f *launchFixture) { f.command.Desktop.PID = 1 },
		"presented quit":        func(f *launchFixture) { f.command.Quit, f.command.Presentation = true, "sidecar-only" },
		"nothing wired":         func(f *launchFixture) { f.service.Live = service.Live{} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLaunchFixture(t, "ready")
			edit(f)
			if got := f.launch(t.Context()); got.Outcome != service.Unknown {
				t.Fatalf("%+v", got)
			}
			if kept := f.ready(); kept.Preparation == nil || kept.Operation != nil || len(f.children()) != 0 {
				t.Fatalf("%+v", kept)
			}
		})
	}
}

// The request is out: nothing but the whole and closed acknowledgement counts.
func TestLaunchKeepsAnUnansweredRequestUnknown(t *testing.T) {
	for _, mode := range []string{"silent", "nothing", "partial", "trailing", "no end", "other operation"} {
		for _, quit := range []bool{false, true} {
			t.Run(fmt.Sprint(mode, quit), func(t *testing.T) {
				f := newLaunchFixture(t, mode)
				f.command.Quit = quit
				f.command.Until = time.Now().Add(2 * time.Second)
				got := f.launch(t.Context())
				want := settled.HandoffUnknown
				if late := mode == "silent" || mode == "no end"; late && quit {
					want = settled.QuitUnknown
				}
				if got.Outcome != service.Unknown || got.Code != want || f.request() == "" {
					t.Fatalf("%+v", got)
				}
				if kept := f.ready(); kept.Operation == nil || kept.Helper == nil || kept.Helper.ProcessStart == "" {
					t.Fatalf("%+v", kept)
				}
				f.again()
			})
		}
	}
}

func TestLaunchStoppedWhileTheHelperIsSilent(t *testing.T) {
	f := newLaunchFixture(t, "silent")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { until(f.dir, "request"); cancel() }()
	began := time.Now()
	if got := f.launch(ctx); got.Outcome != service.Unknown || got.Code != settled.HandoffUnknown {
		t.Fatalf("%+v", got)
	}
	// The adapter gives its work five seconds to stop.
	if time.Since(began) > 4*time.Second {
		t.Error("the launch did not stop")
	}
	if pids := f.children(); len(pids) != 1 || f.Gone(t.Context(), int64(pids[0])) {
		t.Error("the helper was ended", pids)
	}
}

func TestLaunchWithdrawsAProvenRefusal(t *testing.T) {
	f := newLaunchFixture(t, "refused")
	got := f.launch(t.Context())
	kept, record, err := f.disk.Ready(f.command.Root)
	must(t, err)
	if got.Outcome != service.Blocked || got.Code != settled.HelperRefused || got.Reason != "process_identity" || got.Record != record.Digest ||
		kept.Operation != nil || kept.Helper != nil || kept.Staged != nil || f.image.uses != 2 ||
		!f.disk.MatchingRefusal(f.command.Root, f.operation, "process_identity") {
		t.Fatalf("%+v %+v", got, kept)
	}
	f.again()
}

func TestLaunchKeepsAnUnprovenRefusal(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		code       delivery.Code
		edit       func(*launchFixture)
	}{
		{"no exit", "refused and stays", settled.HelperRefused, nil},
		{"another exit", "refused with another exit", settled.HelperRefused, nil},
		{"another reason", "refused with another reason", settled.HelperRefused, nil},
		{"signal", "refused by a signal", settled.HelperRefused, nil},
		{"changed executable", "refused", settled.HelperRefused, func(f *launchFixture) { f.image.changed = func(use int) bool { return use == 2 } }},
		{"slot", "refused", delivery.StagingUnknown, func(f *launchFixture) { f.retain = func() { f.source = false } }},
		{"lost withdrawal", "refused", delivery.StagingUnknown, func(f *launchFixture) { f.records.fail = 4 }},
		{"record", "refused", delivery.StagingUnknown, func(f *launchFixture) {
			f.image.changed = func(use int) bool {
				if use == 2 {
					kept, record, _ := f.disk.Ready(f.command.Root)
					kept.Handle += "-other"
					_, _ = f.disk.Keep(f.command.Root, *kept, record.Digest)
				}
				return false
			}
		}},
		{"journal", "refused", delivery.StagingUnknown, func(f *launchFixture) {
			f.image.changed = func(use int) bool {
				if use == 2 {
					_ = os.WriteFile(filepath.Join(f.command.Root, f.operation.ID, "journal.json"), []byte("{}"), 0o600)
				}
				return false
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLaunchFixture(t, tc.mode)
			if tc.edit != nil {
				tc.edit(f)
			}
			began := time.Now()
			got := f.launch(t.Context())
			if got.Outcome != service.Unknown || got.Code != tc.code || got.Record != "" {
				t.Fatalf("%+v", got)
			}
			if tc.name == "no exit" && (time.Since(began) < 2*time.Second || time.Since(began) > 6*time.Second) {
				t.Error("the exit was not awaited for three seconds", time.Since(began))
			}
			if tc.name != "lost withdrawal" && f.ready().Helper == nil {
				t.Error("the helper was forgotten")
			}
			f.again()
		})
	}
}

func TestLaunchExcludesAnotherLaunch(t *testing.T) {
	f := newLaunchFixture(t, "ready")
	other := f.newService()
	f.retain = func() {
		for _, s := range []*service.Service{f.service, other} {
			got, err := s.Launch(t.Context(), f.command)
			if err != nil || got.Outcome != service.Unknown {
				t.Errorf("a second launch gave %+v, %v", got, err)
			}
		}
	}
	if got := f.launch(t.Context()); got.Outcome != service.Accepted || len(f.children()) != 1 {
		t.Fatalf("%+v %v", got, f.children())
	}
}

// launchAndExit is an engine that ends as soon as its helper answered.
func launchAndExit(dir string) int {
	raw, err := os.ReadFile(filepath.Join(dir, "sent"))
	if err != nil {
		return 31
	}
	p := NewLiveProcess(nil)
	p.state.probe = func(int) (startProbe, error) { return scriptedProbe{measuredStart}, nil }
	p.state.open = func(context.Context, release.Build) (liveImage, error) {
		return &scriptedImage{path: filepath.Join(dir, "helper")}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ack, err := p.Exchange(ctx, raw, release.Build{}, func(context.Context) error { return nil }, func(int64) error { return nil },
		func(context.Context, release.HelperSelfIdentity) error { return nil })
	if err != nil || len(ack) == 0 {
		return 32
	}
	return 0
}

func TestLiveHelperOutlivesTheEngine(t *testing.T) {
	f := newLaunchFixture(t, "ready")
	location := "shared"
	op := f.operation
	raw, err := input.EncodeLive(release.HelperRequest{Schema: "farol.installed-update/1", Action: "apply", Home: f.home, InstallLocation: &location, OperationID: op.ID,
		Source: release.HelperBuild(op.Source), Target: release.HelperBuild(op.Target), Drain: release.HelperDrain{Status: "reconciled", AcceptedSource: op.Source.BuildID, AcceptedTarget: op.Target.BuildID},
		PID: 4321, ProcessStart: "start", WaitSeconds: 120, Relaunch: true, StagedIdentity: release.HelperIdentity{Device: "1", Inode: "2"}, StagedBirth: "3"})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(f.dir, "sent"), raw, 0o600))
	self, err := os.Executable()
	must(t, err)
	engine := exec.Command(self, "launch-and-exit", f.dir)
	if out, err := engine.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	pids := f.children()
	if len(pids) != 1 || f.Gone(t.Context(), int64(pids[0])) {
		t.Fatal("the helper went with the engine", pids)
	}
	put(f.dir, "end", nil)
	until(f.dir, "ended")
	if _, err := os.Lstat(filepath.Join(f.dir, "ended")); err != nil {
		t.Error("the helper did not reach its own end", err)
	}
}

func TestLiveProcessIsOneAttempt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p := NewLiveProcess(nil)
	copied := *p
	pass := func(context.Context) error { return nil }
	exchange := func(p *LiveProcess) error {
		_, err := p.Exchange(ctx, []byte("request"), release.Build{}, pass, func(int64) error { return nil }, func(context.Context, release.HelperSelfIdentity) error { return nil })
		return err
	}
	var never *updaterdomain.NotStarted
	if err := exchange(p); !errors.As(err, &never) || never.Reason != "helper_preflight_failed" {
		t.Fatal(err)
	}
	if err := exchange(&copied); err == nil || errors.As(err, &never) {
		t.Fatal("a second attempt claims that nothing started", err)
	}
	if _, err := p.WaitClosed(ctx, release.HelperSelfIdentity{}); err == nil || p.Close() != nil {
		t.Fatal("observed no helper")
	}
}

// The start is measured by the native probe, which only Darwin has.
func TestLaunchMeasuresTheNativeStart(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("production process measurement runs on Darwin")
	}
	f := newLaunchFixture(t, "ready")
	f.probe = newOwnedState().probe
	if got := f.launch(t.Context()); got.Outcome != service.Accepted {
		t.Fatalf("%+v", got)
	}
	if start := f.ready().Helper.ProcessStart; start == "" || start == measuredStart {
		t.Fatalf("start %q", start)
	}
}
