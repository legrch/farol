// A process that dies after any step of a drain leaves a journal that the
// next process reads: the original stop's owner over the real stop journal in a
// reopened access store names the phase that was reached, and a new change is
// refused until the stop is complete.
package authority_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	startcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	stopcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// steps are the durable records and effects of one drain in their order, each
// with the phase a journal holds once it is done; empty once it is complete.
var steps = []struct {
	point string
	phase string
}{
	{"admission_intent", "admission_intent"},
	{"stop_intent", "stop_intent"},
	{"lifecycle:begin", "stop_intent"},
	{"lifecycle:wait", "stop_intent"},
	{"connector:stop", "stop_intent"},
	{"connector:close", "stop_intent"},
	{"lifecycle:confirm", "stop_intent"},
	{"stop_ack", "stop_ack"},
	{"settings_intent", "settings_intent"},
	{"settings:write", "settings_intent"},
	{"settings_ack", "settings_ack"},
	{"cleanup_intent", "cleanup_intent"},
	{"cleanup_ack", "cleanup_ack"},
	{"prerequisite_complete", ""},
	{"apply", ""},
}

// fuse ends the process after the step it names.
type fuse struct {
	at      string
	reached []string
}

type dead struct{}

func (f *fuse) after(point string) {
	f.reached = append(f.reached, point)
	if point == f.at {
		panic(dead{})
	}
}

// recorded is the real stop journal.
type recorded struct {
	*accessrepo.Repo
	f *fuse
}

func (r recorded) BeginStop(ctx context.Context, request journal.StopRequest) (journal.StopEntry, bool, error) {
	entry, first, err := r.Repo.BeginStop(ctx, request)
	if err == nil {
		r.f.after(string(entry.Phase))
	}
	return entry, first, err
}

func (r recorded) AdvanceStop(ctx context.Context, id string, next journal.StopEntry) error {
	err := r.Repo.AdvanceStop(ctx, id, next)
	if err == nil {
		r.f.after(string(next.Phase))
	}
	return err
}

// marked is the real owner of the launch root over its files.
type marked struct {
	*lifecyclecap.Capability
	f *fuse
}

func (m marked) BeginStop(ctx context.Context) (connector.StartRevision, error) {
	revision, err := m.Capability.BeginStop(ctx)
	m.f.after("lifecycle:begin")
	return revision, err
}
func (m marked) WaitForStop(ctx context.Context) error {
	err := m.Capability.WaitForStop(ctx)
	m.f.after("lifecycle:wait")
	return err
}
func (m marked) ConfirmStop(ctx context.Context, seen connector.StartRevision) error {
	err := m.Capability.ConfirmStop(ctx, seen)
	m.f.after("lifecycle:confirm")
	return err
}

// launchRoot is one lifetime's owner of the launch root of the profile.
func launchRoot(t *testing.T, root string) *lifecyclecap.Capability {
	t.Helper()
	files, err := lifecyclerepo.New(filepath.Join(root, "launch"))
	must(t, err)
	owned, err := lifecyclecap.New(files, history{})
	must(t, err)
	return owned
}

type history struct{}

func (history) Preserve(context.Context) (bool, error) { return false, nil }

// stoppable and closable are the tunnel and the session of a row's desktop.
type stoppable struct {
	authorityTunnel
	f *fuse
}

func (s stoppable) Stop() error { s.f.after("connector:stop"); return nil }

type closable struct {
	session
	f *fuse
}

func (c closable) Close(context.Context, capabilityport.CloseOrder) (connector.Closure, error) {
	closure, err := c.d.close()
	c.f.after("connector:close")
	return closure, err
}

type written struct {
	*settingsrepo.Repo
	f *fuse
}

func (w written) ReplaceDocument(p repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	out := w.Repo.ReplaceDocument(p)
	if out.Written == document.Committed {
		w.f.after("settings:write")
	}
	return out
}

// evidence is the connector owner that retained the close.
type evidence struct {
	running *bench
}

func (e evidence) CurrentStopBinding(context.Context) (capabilityport.StopConnectorBinding, error) {
	binding := e.running.Binding()
	return capabilityport.StopConnectorBinding{
		BuildID:             binding.BuildID,
		BackendGeneration:   binding.BackendGeneration,
		RuntimeID:           binding.RuntimeID,
		ConnectorGeneration: binding.ConnectorGeneration,
	}, nil
}

func (evidence) VerifyOriginalClose(_ context.Context, p capabilityport.OriginalClose) error {
	if p.OperationID != id("c1") || p.BackendGeneration != "backend" || p.RuntimeID != "runtime" {
		return errSynthetic
	}
	return nil
}

type boot struct{}

func (boot) Current(context.Context) (string, error) {
	return "22222222-2222-4222-8222-222222222222", nil
}

type clock struct{}

func (clock) Now() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) }

var custody = accessrepo.Binding{
	ProfileID:  "profile",
	OwnerID:    "owner-desktop",
	ComputerID: "00000000-0000-4000-8000-000000000002",
}

// process is one lifetime of the backend over one profile. Its connector runs in
// the first lifetime alone.
// generation is the one the running connector was opened with.
func process(
	t *testing.T, root string, create bool, f *fuse, generation string,
) (*authoritycap.Capability, *stopcap.Capability, *accessrepo.Repo) {
	t.Helper()
	mode := "open"
	if create {
		mode = "create"
	}
	held, err := accessrepo.OpenMode(context.Background(), mode, filepath.Join(root, "custody"), custody, clock{})
	must(t, err)
	continuity := &bench{
		t:          t,
		root:       root,
		generation: generation,
		plan:       plan{Running: create},
	}
	stops := stopcap.New(recorded{held, f}, boot{}, evidence{continuity}, stopcap.Scope{
		ProfileID:         custody.ProfileID,
		OwnerID:           custody.OwnerID,
		ComputerID:        custody.ComputerID,
		BackendGeneration: "backend",
		HostLifetimeID:    "host",
	})
	file, err := settingsrepo.Open(filepath.Join(root, "state"))
	must(t, err)
	configured := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   buildID,
		Documents: written{file, f},
		IDs:       freshIDs(func() string { return id("aa") }),
	}))
	_ = configured.Initialize(context.Background(), false)
	must(t, err)
	ids := 0
	stopping := marked{launchRoot(t, root), f}
	continuity.reservation = reservationcap.New(reservationcap.Deps{
		Desktop: continuity,
		Slot:    benchSlot{bench: continuity},
		Stops:   stops,
		Records: configured,
		Starts:  over(continuity, stopping, stoppable{authorityTunnel{d: continuity}, f}, closable{session{d: continuity}, f}),
	})
	continuity.service = authoritycap.New(authoritycap.Deps{
		Reservation: continuity.reservation,
		Records:     configured,
		Stops:       stops,
		Continuity:  continuity,
		Lifecycle:   stopping,
		Starts:      over(continuity, stopping, stoppable{authorityTunnel{d: continuity}, f}, closable{session{d: continuity}, f}),
		Session:     continuity,
		Slot:        benchSlot{bench: continuity},
		Resume:      events{},
		Desktop:     continuity,
		Now:         clock{}.Now,
		IDs:         freshIDs(func() string { ids++; return id([]string{"01", "02", "03", "04"}[(ids-1)%4]) }),
	})
	return continuity.service, stops, held
}

// run makes one change and says whether the process died in it.
func run(t *testing.T, s *authoritycap.Capability, f *fuse, text string) (result *authoritycap.ChangeResult, died bool) {
	t.Helper()
	value, err := document.Decode([]byte(text))
	must(t, err)
	command, _ := value.(*document.Object)
	defer func() {
		if cause := recover(); cause != nil {
			if _, ours := cause.(dead); !ours {
				panic(cause)
			}
			died = true
		}
	}()
	result, err = s.Change(context.Background(), authoritycap.ChangeCommand{Command: command}, func(context.Context) (connector.Recorded, error) {
		f.after("apply")
		return connector.Recorded{Status: connector.RecordDone}, nil
	})
	must(t, err)
	return result, false
}

func profile(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for _, name := range []string{"state", "custody", "launch"} {
		must(t, os.Mkdir(filepath.Join(root, name), 0o700))
	}
	for _, c := range load(t, "authority-change-cases.json") {
		if c.Name == "document:ready" {
			must(t, os.WriteFile(filepath.Join(root, "state", "config.json"), []byte(c.Text), 0o600))
		}
	}
	return root
}

func saved(t *testing.T, root string) *document.Object {
	t.Helper()
	file, err := settingsrepo.Open(filepath.Join(root, "state"))
	must(t, err)
	d, err := file.LoadDocument()
	must(t, err)
	return d
}

const folderChange = `{"kind":"computer.update-access","workspaceId":"00000000-0000-4000-8000-000000000001","access":"write"}`

func TestADeathAfterEveryStepLeavesAReadableJournal(t *testing.T) {
	whole := &fuse{}
	s, _, held := process(t, profile(t), true, whole, "1")
	result, _ := run(t, s, whole, folderChange)
	must(t, held.Close())
	var points []string
	for _, step := range steps {
		points = append(points, step.point)
	}
	if result.Status != authoritycap.Done || !slices.Equal(whole.reached, points) {
		t.Fatal(result.Status, result.Code, whole.reached)
	}
	for at, step := range steps {
		t.Run(step.point, func(t *testing.T) {
			root := profile(t)
			before := settings.DocumentDigest(saved(t, root))
			f := &fuse{at: step.point}
			s, _, held := process(t, root, true, f, "1")
			if _, died := run(t, s, f, folderChange); !died || !slices.Equal(f.reached, points[:at+1]) {
				t.Fatal("the process did not die there", f.reached)
			}
			must(t, held.Close())

			next := &fuse{}
			again, stops, reopened := process(t, root, false, next, "1")
			defer reopened.Close()
			ledger, err := stops.Status(context.Background())
			must(t, err)
			pending := step.phase != ""
			phase := map[bool]string{
				true:  step.phase,
				false: string(journal.StopComplete),
			}[pending]
			if len(ledger.Entries) != 1 || ledger.Pending() != pending ||
				string(ledger.Entries[0].Phase) != phase || ledger.Entries[0].Request.OperationID != id("01") {
				t.Fatal("the next process reads", ledger)
			}
			// The settings moved only after their intent was recorded, and to
			// the document it names.
			now := settings.DocumentDigest(saved(t, root))
			entry, err := reopened.ObserveOriginalStop(context.Background(), id("01"))
			must(t, err)
			if moved := at >= slices.Index(points, "settings:write"); moved != (now != before) ||
				moved && entry.SettingsIntent.NextDigest != now {
				t.Fatal("settings", moved, now, before)
			}
			// The journal holds the digest of the cleanup.
			if want := (journal.Removal{
				ParentOperationID: id("01"),
				EffectID:          id("04"),
			}).Digest(); at >= slices.Index(points, "cleanup_ack") &&
				entry.CleanupAck.Digest != want {
				t.Fatal("cleanup digest", entry.CleanupAck.Digest)
			}
			// A lifecycle Stop that nobody confirmed stays on disk; the next
			// lifetime reads it as unconfirmed and proves nothing of it.
			unconfirmed, err := launchRoot(t, root).HasUnconfirmedStop(context.Background())
			must(t, err)
			if begun := at >= slices.Index(points, "lifecycle:begin"); unconfirmed != begun {
				t.Fatal("the lifecycle's marker", unconfirmed, begun)
			}
			// Until the stop is complete, or a fresh start has proven the run that
			// wrote it over, no new change runs.
			got, _ := run(t, again, next, `{"kind":"computer.rename","name":"Another"}`)
			if pending && (got.Status != authoritycap.Refused || got.Code != "AUTHORITY_STOP_UNFINISHED" || got.Applied) ||
				!pending && got.Status != authoritycap.Done {
				t.Fatal("a change after the death", got.Status, got.Code)
			}
			// The release leaves the settings and the entry as the death left
			// them, whatever phase that was.
			kept := settings.DocumentDigest(saved(t, root))
			bound, err := reopened.SettleInheritedStop(context.Background(), true)
			must(t, err)
			after, err := reopened.ObserveOriginalStop(context.Background(), id("01"))
			must(t, err)
			if bound || after.Phase != entry.Phase || settings.DocumentDigest(saved(t, root)) != kept {
				t.Fatal("the release", bound, after.Phase)
			}
			if got, _ := run(t, again, &fuse{}, `{"kind":"computer.rename","name":"Released"}`); pending && got.Status != authoritycap.Done {
				t.Fatal("a change after the release", got.Status, got.Code)
			}
		})
	}
}

// A connector opened under another generation than the saved settings name is
// not stopped: the journal could never take the settings of that stop.
func TestAConnectorOfAnotherGenerationIsNotStopped(t *testing.T) {
	root := profile(t)
	before := settings.DocumentDigest(saved(t, root))
	f := &fuse{}
	s, stops, held := process(t, root, true, f, "2")
	defer held.Close()
	result, _ := run(t, s, f, folderChange)
	ledger, err := stops.Status(context.Background())
	must(t, err)
	if result.Status != authoritycap.Refused || result.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || result.Applied ||
		len(ledger.Entries) != 0 || len(f.reached) != 0 || settings.DocumentDigest(saved(t, root)) != before {
		t.Fatal(result.Status, result.Code, ledger.Entries, f.reached)
	}
}

// The owner's Stop records nothing in the journal. A death after any of its
// steps leaves a lifecycle marker that the next lifetime reads as unconfirmed,
// and its own Stop confirms.
func TestADeathAfterEveryStepOfTheOwnersStop(t *testing.T) {
	steps := []string{"lifecycle:begin", "lifecycle:wait", "connector:stop", "connector:close", "lifecycle:confirm"}
	// halting is one lifetime's owner of the stops over the real journal and
	// the real launch root.
	halting := func(t *testing.T, root string, create bool, f *fuse) (*startcap.Capability, marked, *accessrepo.Repo) {
		t.Helper()
		_, stops, held := process(t, root, create, &fuse{}, "1")
		desktop := &bench{
			t:    t,
			root: root,
			plan: plan{Running: true},
		}
		lifetime := marked{launchRoot(t, root), f}
		return startcap.New(startcap.Deps{
			Slot:      slotcap.New(&sync.Mutex{}),
			Records:   nothingShown{},
			Stops:     stops,
			Lifecycle: lifetime,
			Tunnel:    stoppable{authorityTunnel{d: desktop}, f},
			Session:   closable{session{d: desktop}, f},
			Desktop:   onDesktop{},
			Log:       unlogged{},
			RowIDs:    freshIDs(func() string { return "row" }),
			Now:       time.Now,
		}), lifetime, held
	}
	for at, step := range steps {
		t.Run(step, func(t *testing.T) {
			ctx := context.Background()
			root, f := profile(t), &fuse{at: step}
			stopping, _, held := halting(t, root, true, f)
			died := func() (died bool) {
				defer func() {
					if cause := recover(); cause != nil {
						if _, ours := cause.(dead); !ours {
							panic(cause)
						}
						died = true
					}
				}()
				stopping.Stop(ctx, capabilityport.ConnectionStop{Owner: true})
				return false
			}()
			must(t, held.Close())
			if !died || !slices.Equal(f.reached, steps[:at+1]) {
				t.Fatal("the process did not die there", died, f.reached)
			}

			next := &fuse{}
			again, lifetime, reopened := halting(t, root, false, next)
			defer reopened.Close()
			if pending, err := lifetime.HasUnconfirmedStop(ctx); err != nil || !pending {
				t.Fatal("the next lifetime reads no unconfirmed Stop", pending, err)
			}
			result := again.Stop(ctx, capabilityport.ConnectionStop{Owner: true})
			if result.Status != connector.RecordDone || !slices.Equal(next.reached, steps) {
				t.Fatal(result.Status, result.Code, next.reached)
			}
			if pending, err := lifetime.HasUnconfirmedStop(ctx); err != nil || pending {
				t.Fatal("not confirmed", pending, err)
			}
		})
	}
}

// nothingShown is a settings owner which shows nothing: a Stop records none.
type nothingShown struct {
	capabilityport.StartRecords
}

func (nothingShown) Current(context.Context) *document.Object { return nil }

// unlogged drops the rows of the operations log.
type unlogged struct{}

func (unlogged) Write(context.Context, audit.Own) {}
