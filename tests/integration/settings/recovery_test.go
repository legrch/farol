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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	resumesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	authorityroute "github.com/legrch/farol/apps/engine/modules/computer/desktop/authority"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	folderroute "github.com/legrch/farol/apps/engine/modules/computer/desktop/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	resumeroute "github.com/legrch/farol/apps/engine/modules/computer/desktop/resume"
	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	startroute "github.com/legrch/farol/apps/engine/modules/computer/desktop/start"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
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
	capability.ExecutionConnector
	capability.OriginalStops
	capability.ExecutionLifecycle
	capability.WorkspaceContinuity
	authorityroute.Records
	slot *admission.Slot
}

func (around) Facts() capability.ResumeFacts                    { return capability.ResumeFacts{} }
func (around) Changed()                                         {}
func (around) Quiet() (func(), bool)                            { return func() {}, true }
func (around) QuietForUpdate() (func(), bool)                   { return func() {}, true }
func (around) Closed() bool                                     { return false }
func (around) AgentActive() bool                                { return false }
func (around) Running() bool                                    { return false }
func (around) Starting() bool                                   { return false }
func (around) Unresolved() bool                                 { return false }
func (a around) Busy() bool                                     { return a.slot.Busy() }
func (a around) Claim() (func(), bool)                          { return a.slot.Claim() }
func (around) EndChecks()                                       {}
func (around) StopIdle(context.Context) (bool, error)           { return true, nil }
func (around) HasUnconfirmedStop(context.Context) (bool, error) { return false, nil }
func (around) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}

// unconnected is a connector that does not run; nothing here starts one.
type unconnected struct{ capability.ResumeConnector }

func (unconnected) State() capability.ResumeState { return capability.ResumeState{} }

type composed struct {
	t    *testing.T
	base string
	// later is how far the writer's clock is ahead.
	later     time.Duration
	file      *unreadable
	owner     *service.Service
	root      *publicationsvc.Service
	authority *authoritysvc.Service
	folders   *foldersvc.Service
	browser   folderroute.Browse
	slot      *admission.Slot
	window    map[string]envelope.Method
	change    authorityroute.Calls
	resume    *resumesvc.Service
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
	claims, err := operationsvc.New(operationsvc.Dependencies{Gate: new(sync.Mutex), Revoked: func() bool { return false },
		Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable})
	must(t, err)
	c.root, err = publicationsvc.New(publicationsvc.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{},
		Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(publicationsvc.Gate, func() bool) (publicationsvc.Claims, error) {
			return publicationsvc.ClaimFunc(func(operation string) error {
				_, err := claims.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: operation})
				return err
			}), nil
		},
		Store: accessrepo.NewPublication(func() accessrepo.Held { return held }, workspacect.StoreUnavailable),
		Codec: connectordesktop.Digest{},
		Identity: func() repo.PublicationIdentity {
			return repo.PublicationIdentity{ProfileID: scope.ProfileID, BackendGeneration: "backend", OwnerID: scope.OwnerID, ComputerID: composedComputer}
		},
		Clock: func() port.Clock { return accessrepo.Clock{} }, Timers: systemclock.System{}, NewID: envelope.NewID,
		Unavailable: workspacect.StoreUnavailable, PublicationUnknown: settingsdesktop.PublicationUnknown})
	must(t, err)
	publisher := settingsdesktop.Publisher{OwnerID: scope.OwnerID, ComputerID: composedComputer, Root: c.root,
		Select: func(context.Context, wire.ComputerAuthorityPublishRequest, authority.Approval) (any, error) {
			return nil, nil
		}}

	d := &desktop{t: t}
	var reservation authorityroute.Reservation
	c.owner = service.New(service.Dependencies{Documents: c.file, Held: file.Held(), Timers: systemclock.System{}, History: d, Tasks: d, Models: d, Delivery: true,
		WithTimeout: context.WithTimeout, NewID: func() string { return composedComputer },
		Hold:        func(ctx context.Context) (func(), bool) { return reservation.HoldSettled(ctx) },
		Publication: func(ctx context.Context) (func(), string) { return reservation.HoldPublication(ctx) },
		Now:         func() time.Time { return time.Now().Add(c.later) }})
	answered(c.owner.Initialize(ctx, service.InitializeCommand{}))
	answered(c.owner.Attach(ctx, service.AttachCommand{Authority: &policy.Authority{Deactivate: publisher.DeactivateAfterAdmission,
		Publish: func(ctx context.Context, operation string, approval authority.Approval,
			requested wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
			c.file.at("publish")
			return publisher.Approved(ctx, operation, approval, requested)
		}, NewID: envelope.NewID, Now: time.Now}}))

	records := folderroute.Records{Settings: c.owner}
	measured, err := folderrepo.Roots{}.Identity(work)
	must(t, err)
	if added := records.Add(ctx, settings.AddCommand{WorkspaceID: composedFolder, Root: work, Label: "Work",
		Home: house, Access: authority.ReadAccess, RootIdentity: &measured}); added.Status != capability.RecordDone {
		t.Fatal(added.Status, added.Code)
	}
	// Root-scoped files and workspace commands: a passed check gives Shell, so
	// its record moves the approval.
	for _, rule := range []func(settings.State) (settings.Delta, error){
		func(s settings.State) (settings.Delta, error) {
			return settings.SetCommands(s, authority.WorkspaceCommands)
		},
		func(s settings.State) (settings.Delta, error) {
			return settings.SetPolicy(s, authority.RootScopedFiles)
		},
	} {
		if set := answered(c.owner.Change(ctx, service.ChangeCommand{Rule: settings.Ruled(rule)})); set.Status != service.Done {
			t.Fatal(set.Code)
		}
	}

	native, err := filesystem.NewWithFilePolicy(house, authority.RootScopedFiles)
	must(t, err)
	published := folderroute.Published{Root: c.root, Native: native, Clock: func() port.Clock { return accessrepo.Clock{} }}
	beside := around{slot: c.slot}
	c.browser = folderroute.Browse{Open: published.Open}
	c.folders = foldersvc.New(foldersvc.Dependencies{Records: records, Roots: folderrepo.Roots{},
		Browser: c.browser, Connector: beside, Slot: c.slot, BuildID: composedBuild, Home: house,
		Now: time.Now, NewID: folderroute.NewID, WithTimeout: context.WithTimeout})
	beside.Records = authorityroute.Records{Settings: c.owner}
	c.authority = authoritysvc.New(authoritysvc.Dependencies{Records: beside, Stops: beside, Continuity: beside,
		Lifecycle: beside, Connector: beside, Desktop: beside, Now: time.Now, NewID: folderroute.NewID})
	reservation = authorityroute.Reservation{Authority: c.authority}
	claim := settingsrpc.Claims()
	c.window, err = invocation.Open(bind.Settings(c.owner, claim))
	must(t, err)
	c.change = authorityroute.Calls{Authority: c.authority, Folders: c.folders, Settings: service.Changes{Settings: c.owner}, Desktop: beside,
		Slot: c.slot, Commanded: func(context.Context, bool) {}, Holds: authorityroute.NewHolds(), NewID: folderroute.NewID,
		State: bind.SettingsDocument(settingsrpc.New(c.owner).Shown), Claim: claim}
	c.resume = resumesvc.New(resumesvc.Dependencies{
		Records: resumeroute.Records{Settings: c.owner, Now: time.Now}, Checks: records,
		Connector: unconnected{}, Desktop: beside,
		Folders:   resumeroute.Folders{Authority: c.authority, Folders: c.folders, Desktop: beside, Slot: resumeroute.Slot{Owner: c.slot}},
		Authority: resumeroute.Reservation{Owner: startroute.Reservation{Authority: c.authority}},
		Slot:      resumeroute.Slot{Owner: c.slot}, Timers: systemclock.System{}, BuildID: composedBuild})
	t.Cleanup(func() { _, _ = c.resume.Close(context.Background(), resumesvc.CloseCommand{}) })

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
			outcome, err := c.change.Methods()["computer.authority.change"].Handle(ctx, envelope.Request{OperationID: "access", Body: body})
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
			held, err := c.authority.Hold(ctx, authoritysvc.HoldCommand{Holder: authoritysvc.ConnectorStart})
			must(t, err)
			if !c.stays() {
				t.Fatal("published beside a holder of the authority")
			}
			held.Release()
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
			marked := folderroute.Records{Settings: c.owner}.MarkUnknown(ctx, composedFolder)
			if marked.Status != capability.RecordDone || !c.saved().Flag("setup.computer.outcomeUnknown") {
				t.Fatal(marked.Status, marked.Code)
			}
			c.file.set(func() { c.file.armed = failures })
			launched, err := c.resume.Launch(ctx, resumesvc.LaunchCommand{Environment: "preview", BuildEnvironment: "preview",
				PreviousRunClean: true, Settled: true})
			must(t, err)
			view, err := c.resume.View(ctx, resumesvc.ViewQuery{})
			must(t, err)
			saved := c.saved()
			if launched.Outcome != resumesvc.Passed || view.Check != "" || c.file.unarmed() != 0 ||
				saved.Flag("setup.computer.outcomeUnknown") || !strings.Contains(string(document.Compact(saved)), `"accessCheck":{"buildId":"`+composedBuild) {
				t.Fatal(launched.Outcome, view.Check, c.file.unarmed())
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
	outcome, err := c.change.Methods()["computer.authority.change"].Handle(ctx, envelope.Request{OperationID: "access", Body: body})
	must(t, err)
	var changed wire.ComputerAuthorityChanged
	must(t, json.Unmarshal(outcome.Data, &changed))
	if changed.Status != "refused" || changed.State.Served != "none" || c.saved().Count("revision") != before || c.readable() {
		t.Fatalf("%+v", changed)
	}
	full(true)
	// The resume is told that it may not start a connector yet.
	records := resumeroute.Records{Settings: c.owner, Now: time.Now}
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
	outcome, err := c.change.Methods()["computer.authority.change"].Handle(context.Background(),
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
				entered, let := make(chan struct{}), make(chan struct{})
				go func() {
					_, _ = c.owner.Change(ctx, service.ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
						close(entered)
						<-let
						return d, nil
					}})
				}()
				within(t, "the turn taken", entered)
				release = sync.OnceFunc(func() { close(let) })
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
	outcome, err := c.change.Methods()["computer.authority.change"].Handle(ctx, envelope.Request{OperationID: "remove", Body: body})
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
