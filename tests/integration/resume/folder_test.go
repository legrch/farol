package resume_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	resumecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/resume"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

const workspaceID = "00000000-0000-4000-8000-000000000002"

// around is what stands beside the two real owners of a folder check: the
// desktop's facts, the connector, the stop journal, the lifecycle and the read
// of the folder.
type around struct {
	owner       *settingscap.Capability
	file        *memory
	root        string
	facts       host.Facts
	running     bool
	pending     bool
	slot        *slotcap.Capability
	lifecycle   error
	reservation *reservationcap.Capability
	measured    authority.RootIdentity
	asked       []string
	revision    uint64
	// reading runs while the folder is inspected.
	reading func()
}

func (a *around) Facts() host.Facts { return a.facts }
func (a *around) Quiet() func() {
	panic("a check takes no quiet")
}

// The authority's ports.
func (a *around) Current(ctx context.Context) *document.Object {
	return a.owner.Current(ctx)
}
func (a *around) Miss(context.Context) {}
func (a *around) Record(ctx context.Context, change request.Change) connector.Recorded {
	return a.owner.Record(ctx, change)
}
func (a *around) Announce(ctx context.Context, change request.Change) func(bool) string {
	return a.owner.Announce(ctx, change)
}
func (a *around) RecordStop(context.Context, capabilityport.AuthorityRecordsStopParams) *capabilityport.AuthorityRecordsStopResult {
	panic("a check stops nothing")
}
func (a *around) Status(context.Context) (journal.StopLedger, error) {
	if a.pending {
		return journal.StopLedger{Entries: []journal.StopEntry{{}}}, nil
	}
	return journal.StopLedger{}, nil
}
func (a *around) Begin(context.Context, journal.StopRequest) (*capabilityport.OriginalStopBeginResult, error) {
	panic("a check begins no stop")
}
func (a *around) Advance(context.Context, capabilityport.AdvanceParams) (journal.StopEntry, error) {
	panic("a check advances no stop")
}

type lifecycle struct {
	a *around
}

func (l lifecycle) HasUnconfirmedStop(context.Context) (bool, error) {
	return false, nil
}
func (l lifecycle) ConfirmedStop(context.Context, connector.StartRevision) *capabilityport.ConfirmedStop {
	return nil
}

type connectorOwner struct {
	capabilityport.AuthorityStarts
	capabilityport.AuthoritySlot
	a *around
}

func (c connectorOwner) State() connector.Process {
	return connector.Process{Running: c.a.running}
}
func (c connectorOwner) Busy() bool                 { return false }
func (c connectorOwner) Binding() *identity.Binding { return nil }

func (c connectorOwner) StopIdle(context.Context) (bool, error) {
	c.a.asked = append(c.a.asked, "begin")
	if c.a.lifecycle != nil {
		return true, c.a.lifecycle
	}
	c.a.asked = append(c.a.asked, "confirm")
	return true, nil
}

type admissions struct {
	capabilityport.Admissions
	a *around
}

func (d admissions) Facts() host.Facts {
	return d.a.facts
}

// The folder owner's ports.
type browser struct {
	capabilityport.FolderBrowser
	a *around
}

func (b browser) Inspect(context.Context, capabilityport.FolderScope) (*capabilityport.FolderInspection, error) {
	b.a.asked = append(b.a.asked, "inspect")
	if b.a.reading != nil {
		b.a.reading()
	}
	return &capabilityport.FolderInspection{Root: workspace.Root{
		Path:   b.a.root,
		Device: b.a.measured.Device,
		Inode:  b.a.measured.Inode,
	}}, nil
}

type unused struct{}

func (unused) Running() bool { return false }

// resumed is the folder check as the resume asks for it, beside the folders'
// owner that makes it.
type resumed struct {
	*authoritycap.Capability
	Folders *foldercap.Capability
}

// checking is both real owners over a settings file in memory and a real folder
// of this test, which the settings approve and have not checked.
func checking(t *testing.T) (resumed, *around, *authoritycap.Capability) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	measured, err := folderrepo.Roots{}.IdentifyRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	file := &memory{}
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   "build",
		Documents: file,
		History:   file,
		IDs:       fixtureIDs(func() string { return "00000000-0000-4000-8000-000000000001" }),
	}))
	owner.Initialize(ctx, false)
	records := owner
	added := records.Record(ctx, request.Added(settings.AddCommand{
		WorkspaceID:  workspaceID,
		Root:         root,
		Label:        "Work",
		Home:         "/nonexistent-home",
		Access:       authority.ReadAccess,
		RootIdentity: &measured,
	}))
	if added.Status != connector.RecordDone {
		t.Fatal(added.Status, added.Code)
	}
	a := &around{
		owner:    owner,
		file:     file,
		root:     root,
		measured: measured,
		revision: added.Document.Count("revision"),
		slot:     slotcap.New(&sync.Mutex{}),
	}
	folders, admit := foldersOver(a)
	return folders, a, admit
}

// foldersOver is the real folder owner behind the real authority owner, over
// the settings and the slot of a.
func foldersOver(a *around, changes ...func(*foldercap.Deps)) (resumed, *authoritycap.Capability) {
	records := a.owner
	deps := foldercap.Deps{
		Records:   records,
		Roots:     folderrepo.Roots{},
		Browser:   browser{a: a},
		Connector: unused{},
		Slot:      a.slot,
		BuildID:   strings.Repeat("a", 64),
		Home:      "/nonexistent-home",
		Now:       func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) },
		Deadlines: systemclock.System{},
	}
	for _, change := range changes {
		change(&deps)
	}
	folders := foldercap.New(deps)
	a.reservation = reservationcap.New(reservationcap.Deps{
		Desktop: admissions{a: a},
		Slot:    connectorOwner{a: a},
		Stops:   a,
		Starts:  connectorOwner{a: a},
		Records: a,
	})
	admit := authoritycap.New(authoritycap.Deps{
		Records:     a,
		Stops:       a,
		Lifecycle:   lifecycle{a},
		Reservation: a.reservation,
		Starts:      connectorOwner{a: a},
		Slot:        connectorOwner{a: a},
		Session:     connectorOwner{a: a},
		Resume:      idleEvents{},
		Desktop:     admissions{a: a},
		Folders:     folders,
		Runtime:     admissions{a: a},
	})
	return resumed{
		Capability: admit,
		Folders:    folders,
	}, admit
}

func (a *around) asks() capabilityport.ResumeVerification {
	revision, confirms := a.revision, a.measured
	return capabilityport.ResumeVerification{
		WorkspaceID: workspaceID,
		Revision:    &revision,
		Confirms:    &confirms,
	}
}

func (a *around) verified(t *testing.T) bool {
	t.Helper()
	state, err := settings.Read(a.Current(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	return state.Computer.Workspaces[0].AccessCheck != nil
}

func TestTheFolderCheckIsTheOwnersOrdinaryCommand(t *testing.T) {
	folders, a, _ := checking(t)
	answer := folders.Verify(context.Background(), a.asks())
	if answer.Status != connector.RecordDone || answer.Code != "" || !a.verified(t) {
		t.Fatal(answer.Status, answer.Code, a.asked)
	}
	// Admitted as a change of the authority: the lifecycle is stopped first.
	if got := strings.Join(a.asked, " "); got != "begin confirm inspect" {
		t.Fatal(got)
	}
}

// unmounted is a folder on a volume that hangs.
type unmounted struct {
	folderrepo.Roots
	mounted chan struct{}
}

func (u unmounted) IdentifyRoot(root string) (authority.RootIdentity, error) {
	<-u.mounted
	return u.Roots.IdentifyRoot(root)
}

// The resume has to tell a folder that did not answer from one that failed its
// check: only the latter may cost it its saved check.
func TestAFolderThatDoesNotAnswerIsToldApartFromOneThatFails(t *testing.T) {
	_, a, _ := checking(t)
	disk := unmounted{mounted: make(chan struct{})}
	defer close(disk.mounted)
	folders, _ := foldersOver(a, func(deps *foldercap.Deps) {
		deps.Roots = disk
		// The bound is spent as soon as the read has begun; a write keeps its own.
		deps.Deadlines = folderTimeout(func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, min(limit, time.Millisecond*10))
		})
	})
	answer := folders.Verify(context.Background(), a.asks())
	if answer.Status != connector.RecordRefused || answer.Code != "WORKSPACE_VERIFICATION_FAILED" || !answer.Unread {
		t.Fatalf("%+v", answer)
	}
}

func TestARefusedFolderCheckReadsNothing(t *testing.T) {
	for name, one := range map[string]struct {
		given func(*around, *authoritycap.Capability)
		code  string
	}{
		"reserved": {func(a *around, _ *authoritycap.Capability) {
			if release := a.reservation.HoldStart(context.Background()); release == nil {
				panic("start refused")
			}
		}, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"pending stop": {func(a *around, _ *authoritycap.Capability) { a.pending = true }, "AUTHORITY_STOP_UNFINISHED"},
		"quitting":     {func(a *around, _ *authoritycap.Capability) { a.facts.Closed = true }, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"running":      {func(a *around, _ *authoritycap.Capability) { a.running = true }, "CONNECTOR_STOP_REQUIRED"},
	} {
		folders, a, admit := checking(t)
		one.given(a, admit)
		answer := folders.Verify(context.Background(), a.asks())
		if answer.Status != connector.RecordRefused || answer.Code != one.code || len(a.asked) != 0 || a.verified(t) {
			t.Fatal(name, answer.Status, answer.Code, a.asked)
		}
	}
}

func TestTheFoldersOwnerJudgesTheCheck(t *testing.T) {
	ctx := context.Background()
	// Another directory than the one Farol measured is refused by that owner.
	folders, a, _ := checking(t)
	asked := a.asks()
	asked.Confirms.Inode = "1"
	answer := folders.Verify(ctx, asked)
	if answer.Status != connector.RecordRefused || answer.Code != "WORKSPACE_ROOT_CHANGED" || a.verified(t) {
		t.Fatal(answer.Status, answer.Code)
	}
	// Settings that moved since the resume read them record nothing.
	folders, a, _ = checking(t)
	a.revision--
	if answer = folders.Verify(ctx, a.asks()); answer.Status != connector.RecordRefused || a.verified(t) {
		t.Fatal(answer.Status, answer.Code)
	}
	// A connector operation that took the slot refuses it before the commit.
	folders, a, _ = checking(t)
	if release := a.slot.Claim(); release == nil {
		t.Fatal("the slot was taken")
	}
	answer = folders.Verify(ctx, a.asks())
	if answer.Status != connector.RecordRefused || answer.Code != "CONNECTOR_STOP_REQUIRED" || a.verified(t) {
		t.Fatal(answer.Status, answer.Code)
	}
}

func TestAnUnconfirmedStopBeforeTheCheckIsUnknown(t *testing.T) {
	folders, a, _ := checking(t)
	a.lifecycle = context.DeadlineExceeded
	answer := folders.Verify(context.Background(), a.asks())
	if answer.Status != connector.RecordUnknown || answer.Code != "CONNECTOR_STOP_UNCONFIRMED" || a.verified(t) {
		t.Fatal(answer.Status, answer.Code, a.asked)
	}
}

// lossy loses the readback of the first renewal the Store writes.
type lossy struct {
	repoport.Publications
	written int
	lost    int
}

func (l *lossy) UpdateApprovalWithPublication(ctx context.Context, params repoport.UpdateApprovalWithPublicationParams) error {
	p := params.Approval
	publish := params.Publish

	err := l.Publications.UpdateApprovalWithPublication(ctx, repoport.UpdateApprovalWithPublicationParams{
		Approval: p,
		Publish:  publish,
	})
	if err == nil {
		l.written++
	}
	return err
}

func (l *lossy) WithOwnerApproval(ctx context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	if l.written > l.lost {
		l.lost++
		return errors.New("SYNTHETIC_LOST_READBACK")
	}
	return l.Publications.WithOwnerApproval(ctx, inspect)
}

type digested struct{}

func (digested) ApprovalDigest(authority.Approval) (string, error) {
	return strings.Repeat("d", 64), nil
}

// expiring publishes the approval of the folder, a minute from its end, so that
// the next read renews it.
func expiring(t *testing.T, a *around, generation uint64) (*browsecap.Capability, *lossy) {
	t.Helper()
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(base, "access")
	if err = os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := accessrepo.Create(state, accessrepo.Binding{
		ProfileID:  "profile",
		OwnerID:    "owner",
		ComputerID: "computer",
	}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	store := &lossy{Publications: accessrepo.NewPublication(func() accessrepo.Held { return held })}
	root, err := publicationcap.New(publicationcap.Deps{
		Effects:    &sync.Mutex{},
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims: computerfixture.Builder(func(publicationcap.Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		}),
		Store: store,
		Codec: digested{},
		Identity: computerfixture.Identity(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:         "profile",
				BackendGeneration: "backend",
				OwnerID:           "owner",
				ComputerID:        "computer",
			}
		}),
		Clock:  computerfixture.Clock(func() clock.Clock { return accessrepo.Clock{} }),
		Timers: systemclock.System{},
		IDs:    computerfixture.IDs(func() (string, error) { return "renewal", nil }),
		Native: computerfixture.Native(func() bool { return true }),
	})
	if err != nil {
		t.Fatal(err)
	}
	fence, err := root.Deactivate(ctx, "withdraw")
	if err != nil {
		t.Fatal(err)
	}
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: generation,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID:  workspaceID,
			Root:         a.root,
			Access:       authority.ReadAccess,
			RootIdentity: a.measured,
		}},
		Capabilities: []authority.Capability{authority.Read, authority.List},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    time.UnixMilli(time.Now().Add(time.Minute).UnixMilli()),
	}
	if _, err := root.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: "publish",
		Prepare: func(context.Context) (*publication.Prepared, error) {
			return &publication.Prepared{
				Approval:         approval,
				Fence:            fmt.Sprint(fence),
				SettingsRevision: "1",
				Renewable:        true,
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	native := filesystemclient.New(a.root)
	return browsecap.New(browsecap.Deps{
		Publication: root,
		Native:      computerfixture.Folders(func() clientport.Folders { return native }),
		Clock:       computerfixture.Clock(func() clock.Clock { return accessrepo.Clock{} }),
	}), store
}

// counted is the folder check with what it answered.
type counted struct {
	capabilityport.ResumeFolders
	answers []capabilityport.ResumeAnswer
}

func (c *counted) Verify(ctx context.Context, verification capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
	answer := c.ResumeFolders.Verify(ctx, verification)
	c.answers = append(c.answers, answer)
	return answer
}

// idle is a connector that is not running and a hold that is always free.
type idle struct {
	capabilityport.ResumeConnector
}

func (idle) State() connector.Process {
	return connector.Process{}
}
func (idle) Held(context.Context) bool   { return false }
func (idle) Stands(context.Context) bool { return false }
func (idle) HoldStart(context.Context) func() {
	return func() {}
}
func (idle) Busy() bool    { return false }
func (idle) Claimed() bool { return false }
func (idle) EndChecks()    {}
func (idle) Claim() func() {
	return func() {}
}

// manual is a timer the test fires.
type manual struct {
	fire chan time.Time
}

func (m manual) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return m.fire, func() bool { return true }
}

func (manual) Ticker(time.Duration) (<-chan time.Time, func()) {
	panic("the resume takes no ticker")
}

// A renewal of the approval written by the check's own read and not read back
// reaches the resume as unknown. The file is read again: as it was, nothing was
// recorded, so Farol looks again after its delay. Where the file cannot be read
// the check is not sent again. Neither records or withdraws evidence by itself.
func TestARenewalThatWasNotReadBackIsUnknownToTheResume(t *testing.T) {
	for name, readable := range map[string]bool{
		"a readable file":            true,
		"a file that cannot be read": false,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			folders, a, _ := checking(t)
			records := a.owner
			if marked := records.Record(ctx, request.Uncertain(workspaceID)); marked.Status != connector.RecordDone {
				t.Fatal(marked.Status, marked.Code)
			}
			state, err := settings.Read(a.Current(ctx))
			if err != nil {
				t.Fatal(err)
			}
			browser, store := expiring(t, a, state.Computer.Generation)
			folders, _ = foldersOver(a, func(deps *foldercap.Deps) {
				*deps = foldercap.Deps{
					Records:   records,
					Roots:     folderrepo.Roots{},
					Browser:   browser,
					Connector: unused{},
					Slot:      a.slot,
					BuildID:   strings.Repeat("a", 64),
					Home:      "/nonexistent-home",
					Now:       time.Now,
					Deadlines: systemclock.System{},
				}
			})
			check, timer := &counted{ResumeFolders: folders}, manual{make(chan time.Time)}
			again := resumecap.New(resumecap.Deps{
				Connection: idleEvents{},
				Records:    a.owner,
				Now:        time.Now,
				Checks:     records,
				Connector:  idle{},
				Folders:    check,
				Desktop:    a,
				Authority:  idle{},
				Slot:       idle{},
				Timers:     timer,
				BuildID:    strings.Repeat("a", 64),
			})
			t.Cleanup(func() { _ = again.Close(context.Background()) })
			before := a.Current(ctx).Count("revision")
			a.file.broken = !readable
			launched, err := again.Launch(ctx, capabilityport.ConnectionLaunch{
				Environment:      "preview",
				BuildEnvironment: "preview",
				PreviousRunClean: true,
				Settled:          true,
			})
			if err != nil {
				t.Fatal(err)
			}
			want := "check-failed"
			if !readable {
				want = "unknown"
			}
			if launched != want || len(check.answers) != 1 || check.answers[0].Status != connector.RecordUnknown || store.written != 1 {
				t.Fatal(launched, check.answers, store.written)
			}
			idled := func() {
				t.Helper()
				if err := again.Idle(ctx); err != nil {
					t.Fatal(err)
				}
			}
			// No command sends it again.
			for range 2 {
				again.Answered()
				idled()
			}
			if len(check.answers) != 1 || a.Current(ctx).Count("revision") != before {
				t.Fatal(check.answers, a.Current(ctx).Count("revision"), before)
			}
			if !readable {
				return
			}
			select {
			case timer.fire <- time.Now():
			case <-time.After(10 * time.Second):
				t.Fatal("no look is waited for")
			}
			idled()
			// The publication owner stays unknown after such a readback, so the
			// second attempt is unknown too: that ends the attempts.
			if len(check.answers) != 2 || check.answers[1].Status != connector.RecordUnknown {
				t.Fatal(check.answers)
			}
			view := again.View(ctx)
			if view.Check != connector.FailedFolder {
				t.Fatal(view)
			}
			select {
			case timer.fire <- time.Now():
				t.Fatal("a third look is waited for")
			case <-time.After(20 * time.Millisecond):
			}
		})
	}
}

// An inspection that did not reach its end records nothing, and the file says
// so: the next look makes the check, which settles the mark. A second one that
// does not end either withdraws nothing and is the last.
func TestAnInspectionThatDoesNotEndWithdrawsNothing(t *testing.T) {
	for name, losses := range map[string]int{
		"once":  1,
		"twice": 2,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			sound, a, _ := checking(t)
			if answer := sound.Verify(ctx, capabilityport.ResumeVerification{WorkspaceID: workspaceID}); answer.Status != connector.RecordDone || !a.verified(t) {
				t.Fatal(answer)
			}
			records := a.owner
			if marked := records.Record(ctx, request.Uncertain(workspaceID)); marked.Status != connector.RecordDone || !a.verified(t) {
				t.Fatal(marked.Status, marked.Code)
			}
			left := losses
			folders, _ := foldersOver(a, func(deps *foldercap.Deps) {
				deps.Browser = losing{browser{a: a}, &left}
			})
			check, timer := &counted{ResumeFolders: folders}, manual{make(chan time.Time)}
			again := resumecap.New(resumecap.Deps{
				Connection: idleEvents{},
				Records:    a.owner,
				Now:        time.Now,
				Checks:     records,
				Connector:  idle{},
				Folders:    check,
				Desktop:    a,
				Authority:  idle{},
				Slot:       idle{},
				Timers:     timer,
				BuildID:    strings.Repeat("a", 64),
			})
			t.Cleanup(func() { _ = again.Close(context.Background()) })
			launched, err := again.Launch(ctx, capabilityport.ConnectionLaunch{
				Environment:      "preview",
				BuildEnvironment: "preview",
				PreviousRunClean: true,
				Settled:          true,
			})
			if err != nil || launched != "check-failed" || !a.verified(t) {
				t.Fatal(launched, err)
			}
			select {
			case timer.fire <- time.Now():
			case <-time.After(10 * time.Second):
				t.Fatal("no look is waited for")
			}
			if err := again.Idle(ctx); err != nil {
				t.Fatal(err)
			}
			marked := a.Current(ctx).Flag("setup.computer.outcomeUnknown")
			if len(check.answers) != 2 || !a.verified(t) || marked != (losses == 2) {
				t.Fatal(check.answers, a.verified(t), marked)
			}
			if losses == 1 {
				return
			}
			view := again.View(ctx)
			if view.Check != connector.FailedFolder {
				t.Fatal(view)
			}
			select {
			case timer.fire <- time.Now():
				t.Fatal("a third look is waited for")
			case <-time.After(20 * time.Millisecond):
			}
		})
	}
}

// losing is a browser whose next inspections do not reach their end.
type losing struct {
	browser
	left *int
}

func (l losing) Inspect(ctx context.Context, scope capabilityport.FolderScope) (*capabilityport.FolderInspection, error) {
	if *l.left > 0 {
		*l.left--
		return nil, &domain.FolderFailure{
			Code:    folder.CodeReadFailed,
			Unknown: true,
		}
	}
	return l.browser.Inspect(ctx, scope)
}

// unchecked is the folders' owner whose check reads nothing in time.
type unchecked struct {
	capabilityport.ResumeFolders
}

func (unchecked) Verify(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
	return capabilityport.ResumeAnswer{
		Status: connector.RecordRefused,
		Code:   "WORKSPACE_VERIFICATION_FAILED",
		Unread: true,
	}
}

// failing is a folder whose volume stops answering when the test says so.
type failing struct {
	folderrepo.Roots
	hangs   *atomic.Bool
	entered chan struct{}
	mounted chan struct{}
}

func (f failing) IdentifyRoot(root string) (authority.RootIdentity, error) {
	if f.hangs.Load() {
		f.entered <- struct{}{}
		<-f.mounted
	}
	return f.Roots.IdentifyRoot(root)
}

// The look that follows an unread check measures the same folder. It is bounded
// too: the resume goes on to what was queued behind it, and closes.
func TestAMeasurementThatHangsDoesNotHoldTheResume(t *testing.T) {
	ctx := context.Background()
	_, a, _ := checking(t)
	records := a.owner
	if marked := records.Record(ctx, request.Uncertain(workspaceID)); marked.Status != connector.RecordDone {
		t.Fatal(marked.Status, marked.Code)
	}
	disk := failing{
		hangs:   &atomic.Bool{},
		entered: make(chan struct{}, 1),
		mounted: make(chan struct{}),
	}
	defer close(disk.mounted)
	bounds := make(chan context.CancelFunc, 16)
	folders, _ := foldersOver(a, func(deps *foldercap.Deps) {
		deps.Roots = disk
		// The bound of a folder read ends when the test says so.
		deps.Deadlines = folderTimeout(func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
			if limit != 20*time.Second {
				return context.WithTimeout(ctx, limit)
			}
			bounded, end := context.WithCancel(ctx)
			bounds <- end
			return bounded, end
		})
	})
	again := resumecap.New(resumecap.Deps{
		Connection: idleEvents{},
		Records:    a.owner,
		Now:        time.Now,
		Checks:     records,
		Connector:  idle{},
		Folders:    unchecked{folders},
		Desktop:    a,
		Authority:  idle{},
		Slot:       idle{},
		Timers:     systemclock.System{},
		BuildID:    strings.Repeat("a", 64),
	})
	within, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	launched, err := again.Launch(within, capabilityport.ConnectionLaunch{
		Environment:      "preview",
		BuildEnvironment: "preview",
		PreviousRunClean: true,
		Settled:          true,
	})
	if err != nil || launched != "waiting" {
		t.Fatal(launched, err)
	}
	<-bounds
	before := a.Current(ctx).Count("revision")
	disk.hangs.Store(true)
	again.Answered()
	select {
	case <-disk.entered:
	case <-within.Done():
		t.Fatal("the folder was not measured again")
	}
	idle := make(chan error, 1)
	go func() {
		idle <- again.Idle(within)
	}()
	select {
	case end := <-bounds:
		end()
	case <-within.Done():
		t.Fatal("the measurement has no bound")
	}
	if err := <-idle; err != nil {
		t.Fatal("what was queued did not run", err)
	}
	view := again.View(within)
	if view.Check != connector.WaitingFolder || a.Current(ctx).Count("revision") != before {
		t.Fatal(view, a.Current(ctx).Count("revision"), before)
	}
	if err := again.Close(within); err != nil {
		t.Fatal("the resume did not close", err)
	}
}

type folderTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f folderTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (folderTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
