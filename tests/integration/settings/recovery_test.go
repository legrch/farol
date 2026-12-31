//go:build darwin || linux

// A settings write that fails at the file port, over the composed
// core: the real settings file, access store, publication, folder, authority and
// resume owners, and the window's own wire.
package settings_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	documentcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/document"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	resumesvc "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/resume"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	bound "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
)

const (
	composedComputer = "00000000-0000-4000-8000-0000000000c1"
	composedFolder   = "00000000-0000-4000-8000-000000000002"
	composedBuild    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// unreadable is the real file with the readings that follow one write failing.
type unreadable struct {
	*store.File
	// mu guards the rest: the writer restores beside the test.
	mu sync.Mutex
	// armed readings fail after the next write; failing are those still to fail.
	armed, failing int
	// full refuses every write before anything is sent, as a full disk does.
	full bool
	// stalls holds the next arrival at a point until its channel closes.
	stalls map[string]chan struct{}
}

// stall holds the next arrival at point, until the answered call.
func (u *unreadable) stall(point string) (arrived <-chan struct{}, release func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	reached, open := make(chan struct{}), make(chan struct{})
	if u.stalls == nil {
		u.stalls = map[string]chan struct{}{}
	}
	u.stalls[point] = open
	u.stalls[point+" reached"] = reached
	return reached, sync.OnceFunc(func() { close(open) })
}

func (u *unreadable) at(point string) {
	u.mu.Lock()
	open, reached := u.stalls[point], u.stalls[point+" reached"]
	delete(u.stalls, point)
	delete(u.stalls, point+" reached")
	u.mu.Unlock()
	if open != nil {
		close(reached)
		<-open
	}
}

func (u *unreadable) Load() (*document.Object, error) {
	u.at("load")
	if u.fails() {
		return nil, errSynthetic
	}
	return u.File.Load()
}

func (u *unreadable) Room() error {
	u.at("room")
	if u.isFull() {
		return errSynthetic
	}
	return u.File.Room()
}

func (u *unreadable) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	u.at("save")
	if u.isFull() {
		return false, errSynthetic
	}
	attempted, err := u.File.Save(next, fence)
	if attempted && err == nil {
		u.set(func() { u.failing, u.armed = u.armed, 0 })
	}
	return attempted, err
}

func (u *unreadable) set(change func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	change()
}

// fails takes one of the readings that are to fail.
func (u *unreadable) fails() (failing bool) {
	u.set(func() {
		if failing = u.failing > 0; failing {
			u.failing--
		}
	})
	return failing
}

func (u *unreadable) isFull() (full bool) {
	u.set(func() { full = u.full })
	return full
}

func (u *unreadable) unarmed() (armed int) {
	u.set(func() { armed = u.armed })
	return armed
}

// around is everything no readback concerns: no connector, no Agent, no Quit and
// no stop.
type around struct {
	capability.AuthorityStarts
	capability.OriginalStops
	capability.ExecutionLifecycle
	repo.ContinuityCustody
	service.Authorities
	slot        *admission.Slot
	unconfirmed *bool
}

func (around) Facts() host.Facts                                  { return host.Facts{} }
func (around) Quiet() (func(), bool)                              { return func() {}, true }
func (around) QuietForUpdate() (func(), bool)                     { return func() {}, true }
func (around) Running() bool                                      { return false }
func (around) State() connector.Process                           { return connector.Process{} }
func (around) Binding() (bound.Binding, bool)                     { return bound.Binding{}, false }
func (around) StopIdle(context.Context) (bool, error)             { return true, nil }
func (a around) HasUnconfirmedStop(context.Context) (bool, error) { return *a.unconfirmed, nil }
func (around) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}

// unconnected is a connector that does not run; nothing here starts one.
type unconnected struct{ capability.ResumeConnector }

func (unconnected) State() connector.Process { return connector.Process{} }

type composed struct {
	unconfirmed bool
	t           *testing.T
	base        string
	// later is how far the writer's clock is ahead.
	later       time.Duration
	file        *unreadable
	owner       *service.Service
	root        *publicationsvc.Capability
	authority   *authoritycap.Capability
	reservation *reservationcap.Capability
	folders     *foldercap.Capability
	browser     *browsecap.Capability
	slot        *admission.Slot
	window      map[string]envelope.Method
	change      map[string]envelope.Method
	resume      *resumesvc.Capability
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// compose is a core over one approved and published folder of this test.
func compose(t *testing.T) *composed {
	t.Helper()
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	config, access, house, work := filepath.Join(base, "config"), filepath.Join(base, "access"),
		filepath.Join(base, "home"), filepath.Join(base, "home", "work")
	for _, directory := range []string{config, access, house, work} {
		must(t, mkdir(directory))
	}
	file, err := store.Open(config)
	must(t, err)
	c := &composed{t: t, base: base, file: &unreadable{File: file}, slot: &admission.Slot{}}
	held, err := accessrepo.Create(access, accessrepo.Binding{ProfileID: scope.ProfileID, OwnerID: scope.OwnerID,
		ComputerID: composedComputer}, accessrepo.Clock{})
	must(t, err)
	t.Cleanup(func() { _ = held.Close() })
	claims, err := claimcap.New(claimcap.Dependencies{Gate: new(sync.Mutex), Revoked: func() bool { return false },
		Valid: envelope.ValidID, Unavailable: workspacedomain.Unavailable})
	must(t, err)
	c.root, err = publicationsvc.New(publicationsvc.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{},
		Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(publicationsvc.Gate, func() bool) (func(string) error, error) {
			return func(operation string) error {
				_, err := claims.Claim(context.Background(), claimcap.ClaimCommand{OperationID: operation})
				return err
			}, nil
		},
		Store: accessrepo.NewPublication(func() accessrepo.Held { return held }),
		Codec: connectorinfra.Digest{},
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: scope.ProfileID, BackendGeneration: "backend", OwnerID: scope.OwnerID, ComputerID: composedComputer}
		},
		Clock: func() port.Clock { return accessrepo.Clock{} }, Timers: systemclock.System{}, NewID: envelope.NewID,
		Unavailable: workspacedomain.Unavailable, PublicationUnknown: publicationrules.Unknown,
		Native: func() bool { return true }})
	must(t, err)
	d := &desktop{t: t}
	var reservation struct{ *reservationcap.Capability }
	c.owner = service.New(service.Dependencies{Documents: c.file, Held: file.Held(), Timers: systemclock.System{}, History: d, Tasks: d, Models: d, Delivery: true,
		WithTimeout: context.WithTimeout, NewID: func() string { return composedComputer },
		Hold:        func(ctx context.Context) (func(), bool) { return reservation.HoldSettled(ctx) },
		Publication: func(ctx context.Context) (func(), string) { return reservation.HoldPublication(ctx) },
		Now:         func() time.Time { return time.Now().Add(c.later) }})
	answered(c.owner.Initialize(ctx, service.InitializeCommand{}))
	service.Attach(c.owner, documentcap.New(documentcap.Dependencies{Root: c.root,
		Gate: &sync.Mutex{}, Tasks: noTasks{c.file}, NewID: envelope.NewID, Now: time.Now}))

	records := service.Folders{Settings: c.owner}
	measured, err := folderrepo.Roots{}.Identity(work)
	must(t, err)
	if added := records.Add(ctx, settings.AddCommand{WorkspaceID: composedFolder, Root: work, Label: "Work",
		Home: house, Access: authority.ReadAccess, RootIdentity: &measured}); added.Status != connector.RecordDone {
		t.Fatal(added.Status, added.Code)
	}
	// Root-scoped files and workspace commands: a passed check gives Shell, so
	// its record moves the approval.
	changes := service.Changes{Settings: c.owner}
	shown := answered(c.owner.Snapshot(ctx, service.SnapshotQuery{}))
	for _, request := range []authority.Change{
		{Kind: "commands", CommandGeneration: new(shown.Document.Count("computer.commandGeneration")), Input: []byte(`{"commands":"workspace"}`)},
		{Kind: "policy", Input: []byte(`{"filePolicy":"approved-roots-v1"}`)},
	} {
		apply, err := changes.Applied(request)
		must(t, err)
		set, err := apply(ctx)
		must(t, err)
		if set.Status != connector.RecordDone {
			t.Fatal(set.Code)
		}
	}

	native, err := filesystem.NewWithFilePolicy(house, authority.RootScopedFiles)
	must(t, err)
	beside := around{slot: c.slot, unconfirmed: &c.unconfirmed}
	c.browser = browsecap.New(browsecap.Dependencies{Publication: c.root,
		Native: func() computerstore.Folders { return native }, Clock: func() port.Clock { return accessrepo.Clock{} }})
	c.folders = foldercap.New(foldercap.Dependencies{Records: records, Roots: folderrepo.Roots{},
		Browser: c.browser, Connector: beside, Slot: c.slot, Authority: &reservation, BuildID: composedBuild, Home: house,
		Now: time.Now, NewID: profile.NewID, WithTimeout: context.WithTimeout})
	beside.Authorities = service.Authorities{Settings: c.owner}
	reservation.Capability = reservationcap.New(reservationcap.Dependencies{Desktop: beside, Slot: c.slot, Stops: beside, Starts: beside, Records: beside})
	c.reservation = reservation.Capability
	c.authority = authoritycap.New(authoritycap.Dependencies{Records: beside, Stops: beside, Continuity: beside, Reservation: reservation.Capability,
		Lifecycle: beside, Starts: beside, Session: beside, Slot: c.slot, Ended: func(bool) {}, Desktop: beside, Changes: service.Changes{Settings: c.owner},
		Folders: c.folders, Commanded: func(context.Context, bool) {}, Now: time.Now, NewID: profile.NewID})
	claim := settingsrpc.Claims()
	c.window, err = invocation.Open(bind.Settings(c.owner, claim))
	must(t, err)
	c.change, err = invocation.Open(bind.Authority(c.authority, authoritysvc.New(authoritysvc.Dependencies{Desktop: beside, Slot: c.slot, NewID: profile.NewID, AfterFunc: context.AfterFunc}), settingsrpc.New(c.owner).Shown, claim))
	must(t, err)
	c.resume = resumesvc.New(resumesvc.Dependencies{
		Records: service.Resumes{Settings: c.owner, Now: time.Now}, Checks: records,
		Connector: unconnected{}, Desktop: beside,
		Folders:   c.authority,
		Authority: reservation.Capability,
		Slot:      c.slot, Timers: systemclock.System{}, BuildID: composedBuild})
	t.Cleanup(func() { _ = c.resume.Close(context.Background()) })

	if first := answered(c.owner.Publish(ctx, service.PublishCommand{})); first.Status != service.Done || first.Served.Kind != "granted" {
		t.Fatal(first.Code, first.Served.Kind)
	}
	return c
}

// ask is the window asking for a state later than the one it has, for that long.
func (c *composed) ask(after string, wait time.Duration) wire.SettingsDocumentState {
	c.t.Helper()
	deadline := strconv.FormatInt(time.Now().Add(wait).UnixMilli(), 10)
	outcome, err := c.window["computer.settings.document.next"].Handle(context.Background(),
		envelope.Request{Body: []byte(`{"after":"` + after + `","deadlineMillis":"` + deadline + `"}`)})
	must(c.t, err)
	var state wire.SettingsDocumentState
	must(c.t, json.Unmarshal(outcome.Data, &state))
	return state
}

// next is the window's first asking: the state as it is.
func (c *composed) next() wire.SettingsDocumentState {
	c.t.Helper()
	return c.ask("0", 5*time.Second)
}

// stays asks on for a while and says that no approval came by itself. A restore
// shows its reading of the file before its publication, so one later state is
// not enough.
func (c *composed) stays() bool {
	c.t.Helper()
	state := c.next()
	for until := time.Now().Add(300 * time.Millisecond); state.Served == "none" && time.Now().Before(until); {
		state = c.ask(state.Sequence, 50*time.Millisecond)
	}
	return state.Served == "none"
}

// restored is the window asking on until an approval is served, as far as it is.
func (c *composed) restored() wire.SettingsDocumentState {
	c.t.Helper()
	state := c.next()
	for until := time.Now().Add(5 * time.Second); state.Served != "granted" && time.Now().Before(until); {
		state = c.ask(state.Sequence, 200*time.Millisecond)
	}
	return state
}

func (c *composed) saved() *document.Object {
	c.t.Helper()
	held, err := c.file.File.Load()
	must(c.t, err)
	return held
}

// readable says the folder is read under whatever is published now.
func (c *composed) readable() bool {
	c.t.Helper()
	_, err := c.browser.List(context.Background(), capability.FolderScope{Generation: c.saved().Count("computer.generation"),
		WorkspaceID: composedFolder, RelativePath: "."})
	return err == nil
}

// served says that the publication the window shows is of the saved document.
func (c *composed) served(state wire.SettingsDocumentState) bool {
	return state.Served == "granted" && state.Publication != nil &&
		state.Publication.SettingsRevision == strconv.FormatUint(c.saved().Count("revision"), 10)
}

func TestAnApprovalComesBackByItselfAfterAFailedReadback(t *testing.T) {
	for name, failures := range map[string]int{"the file was read again": 1, "the file was not read again": 2} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c := compose(t)
			if !c.readable() {
				t.Fatal("the folder is not read before the change")
			}
			before := c.saved().Count("revision")
			c.file.set(func() { c.file.armed = failures })
			body, err := json.Marshal(map[string]any{"command": `{"kind":"computer.update-access","workspaceId":"` + composedFolder + `","access":"write"}`,
				"change": map[string]any{"kind": "access", "now": "2026-12-24T09:00:00.000Z",
					"input": `{"workspaceId":"` + composedFolder + `","access":"write"}`}})
			must(t, err)
			outcome, err := c.change["computer.authority.change"].Handle(ctx, envelope.Request{OperationID: "access", Body: body})
			must(t, err)
			var changed wire.ComputerAuthorityChanged
			must(t, json.Unmarshal(outcome.Data, &changed))
			if changed.Status != "unknown" || changed.State.Served != "none" || c.saved().Count("revision") != before+1 {
				t.Fatalf("%+v", changed)
			}
			if c.readable() {
				t.Fatal("served before the file was read back")
			}
			// Another holder of the authority: nothing is published beside it.
			held, ok := c.reservation.HoldStart(ctx)
			if !ok {
				t.Fatal("start refused")
			}
			if !c.stays() {
				t.Fatal("published beside a holder of the authority")
			}
			held()
			// The file still cannot be read: nothing is served.
			c.file.set(func() { c.file.failing = 1 << 20 })
			if !c.stays() {
				t.Fatal("published over a file that was not read")
			}
			c.file.set(func() { c.file.failing = 0 })
			// The window asks for a state, and nobody has to do anything else.
			if state := c.restored(); !c.served(state) {
				t.Fatalf("not published: %+v", state.Publication)
			}
			if !c.readable() {
				t.Fatal("the folder is not read again")
			}
		})
	}
}

// The check of an unknown file mark is written and not read back: the resume
// reads the file again, finds the record, and the approval is published anew.
func TestAResumeSettlesItsCheckByReadingTheFileAgain(t *testing.T) {
	for name, failures := range map[string]int{"the file was read again": 1, "the file was not read again": 2} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c := compose(t)
			marked := service.Folders{Settings: c.owner}.MarkUnknown(ctx, composedFolder)
			if marked.Status != connector.RecordDone || !c.saved().Flag("setup.computer.outcomeUnknown") {
				t.Fatal(marked.Status, marked.Code)
			}
			c.file.set(func() { c.file.armed = failures })
			launched, err := c.resume.Launch(ctx, capability.ConnectionLaunch{Environment: "preview", BuildEnvironment: "preview",
				PreviousRunClean: true, Settled: true})
			must(t, err)
			view, _ := c.resume.View(ctx)
			saved := c.saved()
			if launched != "passed" || view != "" || c.file.unarmed() != 0 ||
				saved.Flag("setup.computer.outcomeUnknown") || !strings.Contains(string(document.Compact(saved)), `"accessCheck":{"buildId":"`+composedBuild) {
				t.Fatal(launched, view, c.file.unarmed())
			}
			// Its reading published the approval, before any window asked.
			if !c.readable() {
				t.Fatal("the folder is not read again")
			}
			if state := c.next(); !c.served(state) {
				t.Fatalf("not published: %s %+v", state.Served, state.Publication)
			}
		})
	}
}

func mkdir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return os.Chmod(path, 0o700)
}

// A write that the file refused outright changed nothing, so the approval comes
// back. Not while the volume is full: the publication's store takes no write
// then either, and one that failed there would end publishing until a restart.
func TestAnApprovalComesBackAfterAWriteTheDiskRefused(t *testing.T) {
	ctx := context.Background()
	c := compose(t)
	before := c.saved().Count("revision")
	access := filepath.Join(c.base, "access")
	full := func(is bool) {
		c.file.set(func() { c.file.full = is })
		mode := os.FileMode(0o700)
		if is {
			mode = 0o500
		}
		must(t, os.Chmod(access, mode))
	}
	defer full(false)
	c.file.set(func() { c.file.full = true })
	body, err := json.Marshal(map[string]any{"command": `{"kind":"computer.update-access","workspaceId":"` + composedFolder + `","access":"write"}`,
		"change": map[string]any{"kind": "access", "now": "2026-12-24T09:00:00.000Z",
			"input": `{"workspaceId":"` + composedFolder + `","access":"write"}`}})
	must(t, err)
	outcome, err := c.change["computer.authority.change"].Handle(ctx, envelope.Request{OperationID: "access", Body: body})
	must(t, err)
	var changed wire.ComputerAuthorityChanged
	must(t, json.Unmarshal(outcome.Data, &changed))
	if changed.Status != "refused" || changed.State.Served != "none" || c.saved().Count("revision") != before || c.readable() {
		t.Fatalf("%+v", changed)
	}
	full(true)
	// The resume is told that it may not start a connector yet.
	records := service.Resumes{Settings: c.owner, Now: time.Now}
	for range 2 {
		if !c.stays() || !records.Owed(ctx) {
			t.Fatal("published on a full volume")
		}
	}
	full(false)
	// The volume is asked again after a while.
	c.later += time.Minute
	if state := c.restored(); !c.served(state) || c.saved().Count("revision") != before {
		t.Fatalf("not published: %s %+v", state.Served, state.Publication)
	}
	if !c.readable() || records.Owed(ctx) {
		t.Fatal("the folder is not read again")
	}
}

// refused is a change that widens what is served and that the disk refuses: the
// approval it withdrew is owed.
func (c *composed) refused(operation string) {
	c.t.Helper()
	c.file.set(func() { c.file.full = true })
	defer c.file.set(func() { c.file.full = false })
	body, err := json.Marshal(map[string]any{"command": `{"kind":"computer.update-access","workspaceId":"` + composedFolder + `","access":"write"}`,
		"change": map[string]any{"kind": "access", "now": "2026-12-24T09:00:00.000Z",
			"input": `{"workspaceId":"` + composedFolder + `","access":"write"}`}})
	must(c.t, err)
	outcome, err := c.change["computer.authority.change"].Handle(context.Background(),
		envelope.Request{OperationID: operation, Body: body})
	must(c.t, err)
	var changed wire.ComputerAuthorityChanged
	must(c.t, json.Unmarshal(outcome.Data, &changed))
	if changed.Status != "refused" || changed.State.Served != "none" {
		c.t.Fatalf("%+v", changed)
	}
}

func within(t *testing.T, what string, over <-chan struct{}) {
	t.Helper()
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Fatal("did not happen:", what)
	}
}

// The window's asking is answered in its own time, however long the restoring of
// an owed approval takes, and the approval then arrives as a later state.
func TestAStateIsAnsweredWhileAnApprovalIsRestoredSlowly(t *testing.T) {
	for _, point := range []string{"load", "turn", "room", "publish"} {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			c := compose(t)
			c.refused("access")
			var release func()
			if point == "turn" {
				// Another change holds the turn.
				var entered <-chan struct{}
				entered, release = c.file.stall("save")
				go func() {
					visit := request.Asked{Kind: "visitStep", Input: []byte(`{"step":"verify"}`)}
					_, _ = c.owner.Record(ctx, service.RecordCommand{Asked: visit})
				}()
				within(t, "the turn taken", entered)
			} else {
				_, release = c.file.stall(point)
			}
			defer release()
			held, err := c.owner.Snapshot(ctx, service.SnapshotQuery{})
			must(t, err)
			after := strconv.FormatUint(held.Sequence, 10)
			var state wire.SettingsDocumentState
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				state = c.ask(after, 300*time.Millisecond)
				// The withdrawal of the publication may show a state of its own.
				for point == "publish" && state.Served == "none" && state.Sequence != after {
					after = state.Sequence
					state = c.ask(after, 300*time.Millisecond)
				}
			}()
			within(t, "an answer", answered)
			if state.Served != "none" {
				t.Fatal("served", state.Served)
			}
			release()
			if state := c.restored(); !c.served(state) {
				t.Fatalf("not published: %s %+v", state.Served, state.Publication)
			}
			if !c.readable() {
				t.Fatal("the folder is not read again")
			}
		})
	}
}

// A removal that the disk refused does not hand the folder out again.
func TestARemovalTheDiskRefusedIsNotServedAgain(t *testing.T) {
	ctx := context.Background()
	c := compose(t)
	c.file.set(func() { c.file.full = true })
	body, err := json.Marshal(map[string]any{"command": `{"kind":"computer.remove-workspace","workspaceId":"` + composedFolder + `"}`,
		"change": map[string]any{"kind": "remove", "now": "2026-12-24T09:00:00.000Z", "input": `{"workspaceId":"` + composedFolder + `"}`}})
	must(t, err)
	outcome, err := c.change["computer.authority.change"].Handle(ctx, envelope.Request{OperationID: "remove", Body: body})
	must(t, err)
	var changed wire.ComputerAuthorityChanged
	must(t, json.Unmarshal(outcome.Data, &changed))
	if changed.Status != "refused" || changed.State.Served != "none" {
		t.Fatalf("%+v", changed)
	}
	c.file.set(func() { c.file.full = false })
	c.later += time.Minute
	for range 2 {
		if !c.stays() || c.readable() {
			t.Fatal("the folder is handed out again")
		}
	}
}

// noTasks is an owner of the tasks that no publication carries anything for. It
// is asked inside each publication, which can be stalled there.
type noTasks struct{ file *unreadable }

func (n noTasks) Carry(context.Context, *peer.DocumentFacts, authority.Approval) (any, error) {
	n.file.at("publish")
	return nil, nil
}

func (c *composed) off(id string) wire.ComputerAuthorityChanged {
	c.t.Helper()
	reply := c.commands(id, "none", nil)
	if reply.Status != "done" {
		c.t.Fatal(reply.Status, reply.Code)
	}
	return reply
}

func (c *composed) commands(id, level string, generation *uint64) wire.ComputerAuthorityChanged {
	c.t.Helper()
	change := &wire.SettingsDocumentChange{Kind: "commands", Now: "2026-12-24T09:00:00.000Z",
		Input: `{"commands":"` + level + `"}`}
	if generation != nil {
		change.CommandGeneration = new(strconv.FormatUint(*generation, 10))
	}
	body, err := json.Marshal(wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.update-commands","commands":"` + level + `"}`, Change: change})
	must(c.t, err)
	out, err := c.change["computer.authority.change"].Handle(c.t.Context(), envelope.Request{OperationID: id, Body: body})
	must(c.t, err)
	var reply wire.ComputerAuthorityChanged
	if out.Status != "ok" {
		c.t.Fatal(out.Status, out.Code)
	}
	must(c.t, json.Unmarshal(out.Data, &reply))
	return reply
}

func TestDirectCommandConsent(t *testing.T) {
	c := compose(t)
	old := c.saved().Count("computer.commandGeneration")
	c.off("withdraw")
	for id, generation := range map[string]*uint64{"missing": nil, "stale": &old} {
		got := c.commands(id, "workspace", generation)
		if got.Status != "refused" || got.Code == nil || *got.Code != string(settings.AuthorityMoved) {
			t.Fatal(id, got.Status, got.Code)
		}
		c.assertOff()
	}
	current := c.saved().Count("computer.commandGeneration")
	if got := c.commands("fresh", "workspace", &current); got.Status != "done" || c.saved().Text("computer.commands") != "workspace" {
		t.Fatal(got.Status, got.Code)
	}
}

type pausedGrant struct {
	capability.GuideAuthority
	capability.GuideConnection
	entered, release chan struct{}
}

func (*pausedGrant) OwnerStops() uint64 { return 0 }
func (*pausedGrant) OwesGuide() bool    { return false }
func (p *pausedGrant) ApplyGuide(ctx context.Context, step access.Step) capability.GuideOutcome {
	if step.Kind == "commands" {
		close(p.entered)
		<-p.release
	}
	return p.GuideAuthority.ApplyGuide(ctx, step)
}

func (c *composed) choice(level string) access.Request {
	d := c.saved()
	return access.Request{OperationID: "choice", WorkspaceID: composedFolder, FolderIDs: []string{composedFolder},
		BuildID: composedBuild, Credential: "missing", ConnectorGeneration: d.Count("connectors.secureMcp.generation"),
		CommandGeneration: new(d.Count("computer.commandGeneration")), Generation: d.Count("computer.generation"), Commands: level, PreviousCommands: d.Text("computer.commands")}
}

func (c *composed) assertOff() {
	c.t.Helper()
	state, err := settings.Read(c.saved())
	must(c.t, err)
	grant := approval.Derive(state.Computer, state.Step, time.Now()).Approval
	if state.Computer.Commands != authority.NoCommands || grant.Network != authority.NoNetwork || slices.Contains(grant.Capabilities, authority.Shell) {
		c.t.Fatal(state.Computer.Commands, grant)
	}
}

func TestCommandConsentOrder(t *testing.T) {
	for _, level := range []string{"full", "workspace"} {
		for _, order := range []string{"off-first", "grant-first", "fresh"} {
			t.Run(level+"/"+order, func(t *testing.T) {
				c := compose(t)
				c.off("initial")
				if order == "fresh" {
					c.off("second")
				}
				choice := c.choice(level)
				pause := &pausedGrant{GuideAuthority: c.authority, entered: make(chan struct{}), release: make(chan struct{})}
				release := sync.OnceFunc(func() { close(pause.release) })
				defer release()
				owner := guide.New(guide.Dependencies{Settings: service.NewGuide(c.owner), Authority: pause, Connection: pause, Resume: pause, BuildID: composedBuild, NewID: profile.NewID})
				started, err := owner.Guide(t.Context(), guide.GuideCommand{Request: choice})
				must(t, err)
				if started.State != "running" {
					t.Fatal(started)
				}
				select {
				case <-pause.entered:
				case <-time.After(3 * time.Second):
					t.Fatal("grant never reached authority")
				}
				if order == "off-first" {
					c.off("second")
				}
				release()
				var answer *guide.ObserveResult
				for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
					answer, err = owner.Observe(t.Context(), guide.ObserveQuery{OperationID: choice.OperationID})
					must(t, err)
					if answer.State != "running" {
						break
					}
					time.Sleep(time.Millisecond)
				}
				if order == "off-first" {
					c.assertOff()
					if answer.State != "changed" {
						t.Fatal(answer)
					}
				} else {
					if c.saved().Text("computer.commands") != level || answer.State != "done" {
						t.Fatal(answer, c.saved().Text("computer.commands"))
					}
					if order == "grant-first" {
						c.off("second")
						c.assertOff()
					}
				}
				if c.saved().Count("computer.commandGeneration") != 2 {
					t.Fatal("withdrawal count", c.saved().Count("computer.commandGeneration"))
				}
			})
		}
	}
}

func TestCommandConsentReplay(t *testing.T) {
	c := compose(t)
	a := c.off("first")
	c.off("second")
	before := c.saved()
	b := c.off("first")
	if a.State.Sequence != b.State.Sequence || before.Count("computer.commandGeneration") != 2 || !document.Same(c.saved(), before) {
		t.Fatal("replayed withdrawal", a.State.Sequence, b.State.Sequence, before.Count("computer.commandGeneration"))
	}
}

func TestCommandWithdrawalRereadsAfterUnknownSave(t *testing.T) {
	ctx := t.Context()
	c := compose(t)
	choice := c.choice("full")
	plan, state := access.New(choice, composedBuild, c.saved(), false)
	if state != "" {
		t.Fatal(state)
	}
	step, state := plan.Next(c.saved())
	if state != "" || !step.CommitsFull() {
		t.Fatal(step, state)
	}
	if got := c.authority.ApplyGuide(ctx, step); got.Status != "done" {
		t.Fatal(got)
	}
	c.file.set(func() { c.file.armed = 2 })
	if got := c.commands("none", "none", nil); got.Status != "unknown" {
		t.Fatal(got.Status, got.Code)
	}
	before := c.saved()
	shown := answered(c.owner.Snapshot(ctx, service.SnapshotQuery{}))
	if !shown.Unread || shown.Document.Text("computer.commands") != "full" || before.Text("computer.commands") != "none" {
		t.Fatal("expected a stale display after the committed withdrawal")
	}
	c.unconfirmed = true
	got := c.commands("workspace", "workspace", new(shown.Document.Count("computer.commandGeneration")))
	if got.Status != "refused" || got.Code == nil || *got.Code != string(settings.AuthorityMoved) || !document.Same(c.saved(), before) {
		t.Fatal(got.Status, got.Code, c.saved().Text("computer.commands"))
	}
	if current := answered(c.owner.Snapshot(ctx, service.SnapshotQuery{})); current.Unread || current.Document.Text("computer.commands") != "none" {
		t.Fatal("the writer did not adopt the narrower saved choice")
	}
}
