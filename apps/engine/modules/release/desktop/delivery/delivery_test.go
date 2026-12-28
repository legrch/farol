package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	sweeprule "github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

const root = "/profile/installed-updates"

var (
	digest   = strings.Repeat("a", 64)
	manifest = selection.Manifest{
		Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: "stable", Product: "Farol", BundleID: "io.github.legrch.farol",
		Version: "0.5.35", BuildVersion: "90", SourceCommit: strings.Repeat("b", 40), SourceTreeDigest: digest, BuildID: digest,
		ArtifactSha256: digest, ArchiveSha256: digest, ArchiveName: "Farol-0.5.35-darwin-arm64.zip", ArchiveSize: 9,
		Platform: "darwin", Arch: "arm64", Signing: "unsigned",
	}
	image = map[string]any{"extractor": "/x", "verifier": "/v", "node": "/n"}
)

// world is the network and the packages behind the service, as a script. The
// service itself is the real one.
type world struct {
	bring  func(ctx context.Context, received func(int64)) error
	open   func(ctx context.Context) error
	search selection.Result
	giveUp error
	// opened is the folder of the last package.
	opened string
	// look finds the images that a sweep handles.
	look  func() (*client.SweepFound, error)
	whole func(context.Context) error
}

// images is an update root in which no update is open.
type images struct {
	client.SweepRoot
	w *world
}

func (i images) Open(string) (client.SweepRoot, error)              { return i, nil }
func (images) Close()                                               {}
func (images) Resting() (bool, error)                               { return true, nil }
func (i images) Settle(context.Context) (*client.SweepFound, error) { return i.w.look() }
func (i images) Prove(ctx context.Context, _ sweeprule.Image) error { return i.w.whole(ctx) }

// begun is an image whose removal has begun, so it goes without any digest.
func begun() (*client.SweepFound, error) {
	return &client.SweepFound{Images: []sweeprule.Image{{Folder: sweeprule.Captures, Name: digest, Retired: ".spent-a"}}}, nil
}

func (w *world) Newer(context.Context, selection.Installed, selection.Channel) selection.Result {
	return w.search
}

func (w *world) Bring(ctx context.Context, folder, _ string, _ download.Archive, received func(int64)) (string, error) {
	return folder + "/handle", w.bring(ctx, received)
}

func (w *world) GiveUp(context.Context, string, string, download.Archive) error { return w.giveUp }

func (w *world) Open(ctx context.Context, folder, _ string, _ selection.Manifest) (string, client.PackageExtraction, error) {
	w.opened = folder
	if w.open != nil {
		if err := w.open(ctx); err != nil {
			return "", nil, err
		}
	}
	return "/unpacked/Farol.app", unpacked{}, nil
}

func (w *world) CleanUp(context.Context, string) lease.Report {
	return lease.Report{Root: &lease.Place{Path: root, Device: 1, Inode: 2}, Kept: make([]lease.Kept, 1)}
}

type unpacked struct{ client.PackageExtraction }

func (unpacked) SameBundle() bool { return true }

func (unpacked) Remove() error { return nil }

// machine is a disk and a process table that say yes. No record is there.
type machine struct{}

func (machine) Pending(string) (*delivery.Intent, error) { return nil, nil }
func (machine) Begin(string, delivery.Intent) error      { return nil }
func (machine) Settle(string) error                      { return nil }
func (machine) InterruptPending(string, delivery.Intent, int64, repo.DeliveryOwner, string, string) error {
	return nil
}
func (machine) Offer(string, delivery.Ready) (string, error) { return digest, nil }
func (machine) Publisher(string) installdomain.SignedRecords {
	return installdomain.SignedRecords{}
}
func (machine) Offered(string) bool                                 { return false }
func (machine) FenceOwned(string, string, repo.DeliveryOwner) error { return nil }
func (machine) NoRoom(error) bool                                   { return false }
func (m machine) Claim(string) (repo.DeliveryOwner, error)          { return m, nil }
func (m machine) Recover(context.Context, string, *lease.Place) (repo.DeliveryOwner, error) {
	return m, nil
}
func (machine) Current(*lease.Place) bool { return true }
func (machine) Whole() bool               { return true }
func (machine) Release()                  {}

func (machine) Make(string, string) (delivery.Identity, error)   { return delivery.Identity{}, nil }
func (machine) Look(string, string) (*repo.DeliveryFound, error) { return nil, nil }
func (machine) Drop(string, string) error                        { return nil }
func (machine) Retire(string, string, delivery.Identity) error   { return nil }
func (machine) Remove(string, string, delivery.Identity) error   { return nil }
func (machine) Self(context.Context) (delivery.Producer, error)  { return delivery.Producer{}, nil }
func (machine) Ended(context.Context, int64, int64) bool         { return true }
func (machine) Select(delivery.Image)                            {}
func (machine) Milliseconds() (int64, bool)                      { return 1, true }

func (machine) Gone(context.Context, int64) bool { return true }
func (machine) Booted() (int64, bool)            { return 0, false }

// restarts are the records of restarts, of which there are none.
type restarts struct{ repo.SettlementRecords }

func (restarts) Marker(string) (*settled.Marker, error)   { return nil, nil }
func (restarts) Restore(string) (*settled.Restore, error) { return nil, nil }
func (restarts) Ready(string) (*settled.Kept, settled.Record, error) {
	return nil, settled.Record{}, nil
}
func (restarts) Receipt(string) (*settled.Receipt, []byte, error) { return nil, nil, nil }

func newWorld() *world {
	return &world{
		search: selection.Result{Candidate: &selection.Candidate{Manifest: manifest, Notes: "notes"}},
		bring:  func(context.Context, func(int64)) error { return nil },
		look:   func() (*client.SweepFound, error) { return &client.SweepFound{}, nil },
	}
}

// desktop is the other end of the pipe.
type desktop struct {
	*Adapter
	t *testing.T
	// begun counts the works that began.
	sent, begun int
}

func (w *world) desktop(t *testing.T) *desktop {
	t.Helper()
	m, d := machine{}, &desktop{t: t}
	d.Adapter = New(work.New(work.Dependencies{Gate: new(sync.Mutex), Timers: clock.System{},
		NewID: func() (string, error) { d.begun++; return "w" + strconv.Itoa(d.begun), nil }}), owner.New(owner.Dependencies{
		Search: w, Fresh: m, Archives: w, Packages: w, Records: m, Updates: restarts{}, Folders: m, Processes: m, Image: m, Clock: m,
		ID: func() string { return strings.Repeat("c", 32) },
	}), sweep.New(images{w: w}))
	return d
}

// close ends the core.
func (d *desktop) close() error {
	_, err := d.works.Close(d.t.Context(), work.CloseCommand{})
	return err
}

func (d *desktop) call(method string, body any) *envelope.Outcome {
	d.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		d.t.Fatal(err)
	}
	d.sent++
	r := envelope.Request{RequestID: "r" + strconv.Itoa(d.sent), Body: data}
	if method != "wait" {
		r.OperationID = "o" + strconv.Itoa(d.sent)
	}
	out, err := d.Methods()["release.delivery."+method].Handle(d.t.Context(), r)
	if err != nil {
		d.t.Fatal(method, err)
	}
	return out
}

func (d *desktop) start(kind string, body any) string {
	d.t.Helper()
	out := d.call("begin", map[string]any{"kind": kind, "root": root, "body": body})
	var begun wire.ReleaseDeliveryBegun
	if out.Status != "ok" || wire.Validate("ReleaseDeliveryBegun", out.Data) != nil || json.Unmarshal(out.Data, &begun) != nil {
		d.t.Fatalf("%s: %+v %s", kind, out, out.Data)
	}
	return begun.Work
}

// next is what one wait says.
func (d *desktop) next(id string) wire.ReleaseDeliveryState {
	d.t.Helper()
	out := d.call("wait", map[string]any{"work": id, "deadlineMillis": strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10)})
	var state wire.ReleaseDeliveryState
	if out.Status != "ok" || wire.Validate("ReleaseDeliveryState", out.Data) != nil || json.Unmarshal(out.Data, &state) != nil {
		d.t.Fatalf("wait: %+v %s", out, out.Data)
	}
	return state
}

// do follows one piece of work to its end.
func (d *desktop) do(kind string, body any) wire.ReleaseDeliveryState {
	d.t.Helper()
	id := d.start(kind, body)
	for {
		if state := d.next(id); state.State != "running" {
			return state
		}
	}
}

func (d *desktop) found() {
	d.t.Helper()
	if state := d.do("find", installed); state.State != "done" {
		d.t.Fatalf("find: %+v", state)
	}
}

var (
	installed = map[string]any{"version": "0.5.34", "buildVersion": "89", "channel": "stable"}
	chosen    = map[string]any{"buildId": digest, "image": image}
	starting  = map[string]any{
		"slot": "/Applications/Farol.app", "version": "0.5.34", "buildVersion": "89", "buildId": digest,
		"sourceCommit": digest[:40], "sourceTreeDigest": digest, "channel": "stable",
	}
	sweeping = map[string]any{"codexConfig": "/home/.codex/config.toml", "buildId": digest}
)

func failed(t *testing.T, state wire.ReleaseDeliveryState, code delivery.Code, unknown bool) {
	t.Helper()
	if state.State != "failed" || state.Code == nil || *state.Code != string(code) || state.Unknown == nil || *state.Unknown != unknown {
		t.Errorf("state = %+v %q, want %s, unknown %v", state, text(state.Code), code, unknown)
	}
}

func TestWhatWaitsRunsBesideTheReader(t *testing.T) {
	for name, method := range newWorld().desktop(t).Methods() {
		if method.Concurrent != (name != "release.delivery.begin") {
			t.Errorf("%s: concurrent %v", name, method.Concurrent)
		}
	}
}

func TestShutdownStopsTheWorkAndJoinsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		ended := false
		w.open = func(ctx context.Context) error {
			<-ctx.Done()
			time.Sleep(time.Second)
			ended = true
			return download.Refuse(selection.Interrupted, download.ReasonCancelled)
		}
		d := w.desktop(t)
		if err := d.close(); err != nil {
			t.Fatal("nothing to stop:", err)
		}
		d = w.desktop(t)
		d.found()
		d.start("download", chosen)
		synctest.Wait()
		if err := d.close(); err != nil || !ended {
			t.Error(err, ended)
		}
		if out := d.call("begin", map[string]any{"kind": "find", "root": root, "body": installed}); out.Status != "refused" {
			t.Errorf("work after the end: %+v", out)
		}
	})
}

func TestShutdownStopsASweepBesideTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.look = begun
		ended := false
		w.whole = func(ctx context.Context) error { <-ctx.Done(); ended = true; return ctx.Err() }
		d := w.desktop(t)
		d.found()
		id := d.start("sweep", sweeping)
		synctest.Wait()
		if err := d.close(); err != nil || !ended {
			t.Error(err, ended)
		}
		failed(t, d.next(id), delivery.StagingUnknown, true)
	})
}

func TestShutdownDoesNotWaitForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		release := make(chan struct{})
		w.open = func(context.Context) error { <-release; return errors.New("late") }
		d := w.desktop(t)
		d.found()
		d.start("download", chosen)
		synctest.Wait()
		if err := d.close(); !errors.Is(err, work.ErrStillWorking) {
			t.Error(err)
		}
		close(release)
	})
}

func (machine) PendingRecord(string) (*delivery.Intent, string, error)      { return nil, "", nil }
func (machine) SettlePair(string, string, string, repo.DeliveryOwner) error { return nil }

func (m machine) GuardFolders(repo.DeliveryOwner, string, string) repo.PendingFolders { return m }

func (m machine) ForOwner(repo.DeliveryOwner) repo.FreshOffers        { return m }
func (m machine) ReserveNew(root string, value delivery.Intent) error { return m.Begin(root, value) }
func (machine) OwnedDigest(string, delivery.Intent) string            { return digest }
func (m machine) OfferNew(root string, value delivery.Ready, _ delivery.Intent) (string, error) {
	return m.Offer(root, value)
}
func (m machine) SettleNew(root string, _ delivery.Intent, _ string, _ repo.DeliveryOwner) error {
	return m.Settle(root)
}
