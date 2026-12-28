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

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	ports "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	authorityapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	browseapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	folderapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	publicationapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	resumeapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	repo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	systemclock "github.com/legrch/farol/pkg/clock"
)

const workspace = "00000000-0000-4000-8000-000000000002"

// around is what stands beside the two real owners of a folder check: the
// desktop's facts, the connector, the stop journal, the lifecycle and the read
// of the folder.
type around struct {
	owner                   *app.Service
	file                    *memory
	root                    string
	facts                   capability.ResumeFacts
	running, agent, pending bool
	slot                    *admission.Slot
	lifecycle               error
	measured                authority.RootIdentity
	asked                   []string
	revision                uint64
	// reading runs while the folder is inspected.
	reading func()
}

func (a *around) Facts() capability.ResumeFacts { return a.facts }
func (a *around) Changed()                      {}
func (a *around) Quiet() (func(), bool)         { panic("a check takes no quiet") }

// The authority's ports.
func (a *around) Current(ctx context.Context) *document.Object {
	return app.Folders{Settings: a.owner}.Current(ctx)
}
func (a *around) Missed(context.Context) {}
func (a *around) Stop(context.Context, capability.StoppedPublication) (capability.Recorded, journal.StopSettingsReceipt) {
	panic("a check stops nothing")
}
func (a *around) Status(context.Context) (journal.StopLedger, error) {
	if a.pending {
		return journal.StopLedger{Entries: []journal.StopEntry{{}}}, nil
	}
	return journal.StopLedger{}, nil
}
func (a *around) Begin(context.Context, journal.StopRequest) (journal.StopEntry, bool, error) {
	panic("a check begins no stop")
}
func (a *around) Advance(context.Context, string, journal.StopPhase, *journal.StopClosure,
	*journal.StopSettingsPlan, *journal.StopSettingsReceipt, *journal.StopCleanupReceipt) (journal.StopEntry, error) {
	panic("a check advances no stop")
}

type lifecycle struct{ a *around }

func (l lifecycle) HasUnconfirmedStop(context.Context) (bool, error) { return false, nil }
func (l lifecycle) ConfirmedStop(context.Context, capability.StartRevision) (capability.ConfirmedStop, bool) {
	return capability.ConfirmedStop{}, false
}

type connectorOwner struct {
	capability.ExecutionConnector
	a *around
}

func (c connectorOwner) Running() bool  { return c.a.running }
func (c connectorOwner) Busy() bool     { return false }
func (c connectorOwner) Starting() bool { return false }

func (c connectorOwner) StopIdle(context.Context) (bool, error) {
	c.a.asked = append(c.a.asked, "begin")
	if c.a.lifecycle != nil {
		return true, c.a.lifecycle
	}
	c.a.asked = append(c.a.asked, "confirm")
	return true, nil
}

type admissions struct {
	capability.AuthorityDesktop
	a *around
}

func (d admissions) Facts() capability.ResumeFacts { return d.a.facts }
func (d admissions) Closed() bool                  { return false }
func (d admissions) AgentActive() bool             { return d.a.agent }

// The folder owner's ports.
type browser struct {
	capability.FolderBrowser
	a *around
}

func (b browser) Inspect(context.Context, capability.FolderScope) (*capability.FolderInspection, error) {
	b.a.asked = append(b.a.asked, "inspect")
	if b.a.reading != nil {
		b.a.reading()
	}
	return &capability.FolderInspection{Root: capability.FolderRoot{
		Path: b.a.root, Device: b.a.measured.Device, Inode: b.a.measured.Inode}}, nil
}

type unused struct{}

func (unused) Running() bool { return false }

// resumed is the folder check as the resume asks for it, beside the folders'
// owner that makes it.
type resumed struct {
	authorityapp.Resumes
	Folders *folderapp.Service
}

// checking is both real owners over a settings file in memory and a real folder
// of this test, which the settings approve and have not checked.
func checking(t *testing.T) (resumed, *around, *authorityapp.Service) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	measured, err := repo.Roots{}.Identity(root)
	if err != nil {
		t.Fatal(err)
	}
	file := &memory{}
	owner := app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
	if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	records := app.Folders{Settings: owner}
	added := records.Add(ctx, settings.AddCommand{WorkspaceID: workspace, Root: root, Label: "Work",
		Home: "/nonexistent-home", Access: authority.ReadAccess, RootIdentity: &measured})
	if added.Status != capability.RecordDone {
		t.Fatal(added.Status, added.Code)
	}
	a := &around{owner: owner, file: file, root: root, measured: measured, revision: added.Document.Count("revision"),
		slot: &admission.Slot{}}
	folders, admit := foldersOver(a)
	return folders, a, admit
}

// foldersOver is the real folder owner behind the real authority owner, over
// the settings and the slot of a.
func foldersOver(a *around, changes ...func(*folderapp.Dependencies)) (resumed, *authorityapp.Service) {
	records := app.Folders{Settings: a.owner}
	deps := folderapp.Dependencies{Records: records, Roots: repo.Roots{}, Browser: browser{a: a},
		Connector: unused{}, Slot: a.slot, BuildID: strings.Repeat("a", 64), Home: "/nonexistent-home",
		Now:         func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) },
		WithTimeout: context.WithTimeout}
	for _, change := range changes {
		change(&deps)
	}
	folders := folderapp.New(deps)
	admit := authorityapp.New(authorityapp.Dependencies{Records: a, Stops: a, Lifecycle: lifecycle{a},
		Connector: connectorOwner{a: a}, Desktop: admissions{a: a}, Folders: folderapp.Approvals{Folders: folders}})
	return resumed{Resumes: authorityapp.Resumes{Authority: admit, Slot: a.slot}, Folders: folders}, admit
}

func (a *around) asks() capability.ResumeVerification {
	revision, confirms := a.revision, a.measured
	return capability.ResumeVerification{WorkspaceID: workspace, Revision: &revision, Confirms: &confirms}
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
	if answer.Status != capability.RecordDone || answer.Code != "" || !a.verified(t) {
		t.Fatal(answer.Status, answer.Code, a.asked)
	}
	// Admitted as a change of the authority: the lifecycle is stopped first.
	if got := strings.Join(a.asked, " "); got != "begin confirm inspect" {
		t.Fatal(got)
	}
}

// unmounted is a folder on a volume that hangs.
type unmounted struct {
	repo.Roots
	mounted chan struct{}
}

func (u unmounted) Identity(root string) (authority.RootIdentity, error) {
	<-u.mounted
	return u.Roots.Identity(root)
}

// The resume has to tell a folder that did not answer from one that failed its
// check: only the latter may cost it its saved check.
func TestAFolderThatDoesNotAnswerIsToldApartFromOneThatFails(t *testing.T) {
	_, a, _ := checking(t)
	disk := unmounted{mounted: make(chan struct{})}
	defer close(disk.mounted)
	folders, _ := foldersOver(a, func(deps *folderapp.Dependencies) {
		deps.Roots = disk
		// The bound is spent as soon as the read has begun; a write keeps its own.
		deps.WithTimeout = func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, min(limit, time.Millisecond*10))
		}
	})
	answer := folders.Verify(context.Background(), a.asks())
	if answer.Status != capability.RecordRefused || answer.Code != "WORKSPACE_VERIFICATION_FAILED" || !answer.Unread {
		t.Fatalf("%+v", answer)
	}
}

func TestARefusedFolderCheckReadsNothing(t *testing.T) {
	for name, one := range map[string]struct {
		given func(*around, *authorityapp.Service)
		code  string
	}{
		"reserved": {func(_ *around, admit *authorityapp.Service) {
			if _, err := admit.Hold(context.Background(), authorityapp.HoldCommand{Holder: authorityapp.ConnectorStart}); err != nil {
				panic(err)
			}
		}, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"pending stop": {func(a *around, _ *authorityapp.Service) { a.pending = true }, "AUTHORITY_STOP_UNFINISHED"},
		"quitting":     {func(a *around, _ *authorityapp.Service) { a.facts.Closed = true }, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"running":      {func(a *around, _ *authorityapp.Service) { a.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"agent":        {func(a *around, _ *authorityapp.Service) { a.agent = true }, "CODEX_HOST_TASK_IN_PROGRESS"},
	} {
		folders, a, admit := checking(t)
		one.given(a, admit)
		answer := folders.Verify(context.Background(), a.asks())
		if answer.Status != capability.RecordRefused || answer.Code != one.code || len(a.asked) != 0 || a.verified(t) {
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
	if answer.Status != capability.RecordRefused || answer.Code != "WORKSPACE_ROOT_CHANGED" || a.verified(t) {
		t.Fatal(answer.Status, answer.Code)
	}
	// Settings that moved since the resume read them record nothing.
	folders, a, _ = checking(t)
	a.revision--
	if answer = folders.Verify(ctx, a.asks()); answer.Status != capability.RecordRefused || a.verified(t) {
		t.Fatal(answer.Status, answer.Code)
	}
	// A connector operation that took the slot refuses it before the commit.
	folders, a, _ = checking(t)
	if _, ok := a.slot.Claim(); !ok {
		t.Fatal("the slot was taken")
	}
	answer = folders.Verify(ctx, a.asks())
	if answer.Status != capability.RecordRefused || answer.Code != "CONNECTOR_STOP_REQUIRED" || a.verified(t) {
		t.Fatal(answer.Status, answer.Code)
	}
}

func TestAnUnconfirmedStopBeforeTheCheckIsUnknown(t *testing.T) {
	folders, a, _ := checking(t)
	a.lifecycle = context.DeadlineExceeded
	answer := folders.Verify(context.Background(), a.asks())
	if answer.Status != capability.RecordUnknown || answer.Code != "CONNECTOR_STOP_UNCONFIRMED" || a.verified(t) {
		t.Fatal(answer.Status, answer.Code, a.asked)
	}
}

// lossy loses the readback of the first renewal the Store writes.
type lossy struct {
	ports.PublicationStore
	written, lost int
}

func (l *lossy) UpdateApprovalWithPublication(ctx context.Context, revision uint64, value authority.Approval, publish func(func() error) error) error {
	err := l.PublicationStore.UpdateApprovalWithPublication(ctx, revision, value, publish)
	if err == nil {
		l.written++
	}
	return err
}

func (l *lossy) WithOwnerApproval(ctx context.Context, inspect func(ports.ApprovalStatus, *authority.Approval) error) error {
	if l.written > l.lost {
		l.lost++
		return errors.New("SYNTHETIC_LOST_READBACK")
	}
	return l.PublicationStore.WithOwnerApproval(ctx, inspect)
}

type digested struct{}

func (digested) ApprovalDigest(authority.Approval) (string, error) {
	return strings.Repeat("d", 64), nil
}

// expiring publishes the approval of the folder, a minute from its end, so that
// the next read renews it.
func expiring(t *testing.T, a *around, generation uint64) (browseapp.Folders, *lossy) {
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
	held, err := accessrepo.Create(state, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	store := &lossy{PublicationStore: accessrepo.NewPublication(func() accessrepo.Held { return held }, workspacect.StoreUnavailable)}
	root, err := publicationapp.New(publicationapp.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{},
		State: &sync.Mutex{},
		Claims: func(publicationapp.Gate, func() bool) (publicationapp.Claims, error) {
			return publicationapp.ClaimFunc(func(string) error { return nil }), nil
		},
		Store: store, Codec: digested{}, Identity: func() ports.PublicationIdentity {
			return ports.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
		},
		Clock: func() port.Clock { return accessrepo.Clock{} }, Timers: systemclock.System{},
		NewID:       func() (string, error) { return "renewal", nil },
		Unavailable: workspacect.StoreUnavailable, PublicationUnknown: func() error { return errors.New("SYNTHETIC_UNKNOWN") }})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := root.Deactivate(ctx, publicationapp.DeactivateCommand{OperationID: "withdraw"})
	if err != nil {
		t.Fatal(err)
	}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: generation,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: workspace, Root: a.root, Access: authority.ReadAccess, RootIdentity: a.measured}},
		Capabilities: []authority.Capability{authority.Read, authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: time.UnixMilli(time.Now().Add(time.Minute).UnixMilli())}
	if _, err := root.Publish(ctx, publicationapp.PublishCommand{OperationID: "publish",
		Prepare: func(context.Context) (*publicationapp.Prepared, error) {
			return &publicationapp.Prepared{Approval: approval, Fence: fmt.Sprint(withdrawn.Fence),
				ExpectedRevision: fmt.Sprint(withdrawn.StoreRevision), SettingsRevision: "1", Renewable: true}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	return browseapp.Folders{Publication: publicationapp.Folders{Root: root}, Native: filesystem.New(a.root),
		Clock: func() port.Clock { return accessrepo.Clock{} }}, store
}

// counted is the folder check with what it answered.
type counted struct {
	capability.ResumeFolders
	answers []capability.ResumeAnswer
}

func (c *counted) Verify(ctx context.Context, verification capability.ResumeVerification) capability.ResumeAnswer {
	answer := c.ResumeFolders.Verify(ctx, verification)
	c.answers = append(c.answers, answer)
	return answer
}

// idle is a connector that is not running and a hold that is always free.
type idle struct{ capability.ResumeConnector }

func (idle) State() capability.ResumeState            { return capability.ResumeState{} }
func (idle) Held(context.Context) bool                { return false }
func (idle) Stands(context.Context) bool              { return false }
func (idle) HoldStart(context.Context) (func(), bool) { return func() {}, true }
func (idle) Busy() bool                               { return false }
func (idle) Claimed() bool                            { return false }
func (idle) EndChecks()                               {}
func (idle) Claim() (func(), bool)                    { return func() {}, true }

// manual is a timer the test fires.
type manual struct{ fire chan time.Time }

func (m manual) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return m.fire, func() bool { return true }
}

func (manual) Ticker(time.Duration) (<-chan time.Time, func()) { panic("the resume takes no ticker") }

// A renewal of the approval written by the check's own read and not read back
// reaches the resume as unknown. The file is read again: as it was, nothing was
// recorded, so Farol looks again after its delay. Where the file cannot be read
// the check is not sent again. Neither records or withdraws evidence by itself.
func TestARenewalThatWasNotReadBackIsUnknownToTheResume(t *testing.T) {
	for name, readable := range map[string]bool{"a readable file": true, "a file that cannot be read": false} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			folders, a, _ := checking(t)
			records := app.Folders{Settings: a.owner}
			if marked := records.MarkUnknown(ctx, workspace); marked.Status != capability.RecordDone {
				t.Fatal(marked.Status, marked.Code)
			}
			state, err := settings.Read(a.Current(ctx))
			if err != nil {
				t.Fatal(err)
			}
			browser, store := expiring(t, a, state.Computer.Generation)
			folders, _ = foldersOver(a, func(deps *folderapp.Dependencies) {
				*deps = folderapp.Dependencies{Records: records, Roots: repo.Roots{}, Browser: browser,
					Connector: unused{}, BuildID: strings.Repeat("a", 64), Home: "/nonexistent-home", Now: time.Now, WithTimeout: context.WithTimeout}
			})
			check, timer := &counted{ResumeFolders: folders}, manual{make(chan time.Time)}
			resume := resumeapp.New(resumeapp.Dependencies{Records: app.Resumes{Settings: a.owner, Now: time.Now}, Checks: records, Connector: idle{},
				Folders: check, Desktop: a, Authority: idle{}, Slot: idle{}, Timers: timer, BuildID: strings.Repeat("a", 64)})
			t.Cleanup(func() { _, _ = resume.Close(context.Background(), resumeapp.CloseCommand{}) })
			before := a.Current(ctx).Count("revision")
			a.file.broken = !readable
			launched, err := resume.Launch(ctx, resumeapp.LaunchCommand{Environment: "preview", BuildEnvironment: "preview",
				PreviousRunClean: true, Settled: true})
			if err != nil {
				t.Fatal(err)
			}
			want := resumeapp.CheckFailed
			if !readable {
				want = resumeapp.Unknown
			}
			if launched.Outcome != want || len(check.answers) != 1 || check.answers[0].Status != capability.RecordUnknown || store.written != 1 {
				t.Fatal(launched.Outcome, check.answers, store.written)
			}
			idled := func() {
				t.Helper()
				if _, err := resume.Idle(ctx, resumeapp.IdleQuery{}); err != nil {
					t.Fatal(err)
				}
			}
			// No command sends it again.
			for range 2 {
				if _, err := resume.Answered(ctx, resumeapp.AnsweredCommand{}); err != nil {
					t.Fatal(err)
				}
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
			if len(check.answers) != 2 || check.answers[1].Status != capability.RecordUnknown {
				t.Fatal(check.answers)
			}
			seen, err := resume.View(ctx, resumeapp.ViewQuery{})
			if err != nil || seen.Check != connector.FailedFolder {
				t.Fatal(seen, err)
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
	for name, losses := range map[string]int{"once": 1, "twice": 2} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			sound, a, _ := checking(t)
			if answer := sound.Verify(ctx, capability.ResumeVerification{WorkspaceID: workspace}); answer.Status != capability.RecordDone || !a.verified(t) {
				t.Fatal(answer)
			}
			records := app.Folders{Settings: a.owner}
			if marked := records.MarkUnknown(ctx, workspace); marked.Status != capability.RecordDone || !a.verified(t) {
				t.Fatal(marked.Status, marked.Code)
			}
			left := losses
			folders, _ := foldersOver(a, func(deps *folderapp.Dependencies) {
				deps.Browser = losing{browser{a: a}, &left}
			})
			check, timer := &counted{ResumeFolders: folders}, manual{make(chan time.Time)}
			resume := resumeapp.New(resumeapp.Dependencies{Records: app.Resumes{Settings: a.owner, Now: time.Now}, Checks: records, Connector: idle{},
				Folders: check, Desktop: a, Authority: idle{}, Slot: idle{}, Timers: timer, BuildID: strings.Repeat("a", 64)})
			t.Cleanup(func() { _, _ = resume.Close(context.Background(), resumeapp.CloseCommand{}) })
			launched, err := resume.Launch(ctx, resumeapp.LaunchCommand{Environment: "preview", BuildEnvironment: "preview",
				PreviousRunClean: true, Settled: true})
			if err != nil || launched.Outcome != resumeapp.CheckFailed || !a.verified(t) {
				t.Fatal(launched, err)
			}
			select {
			case timer.fire <- time.Now():
			case <-time.After(10 * time.Second):
				t.Fatal("no look is waited for")
			}
			if _, err := resume.Idle(ctx, resumeapp.IdleQuery{}); err != nil {
				t.Fatal(err)
			}
			marked := a.Current(ctx).Flag("setup.computer.outcomeUnknown")
			if len(check.answers) != 2 || !a.verified(t) || marked != (losses == 2) {
				t.Fatal(check.answers, a.verified(t), marked)
			}
			if losses == 1 {
				return
			}
			seen, err := resume.View(ctx, resumeapp.ViewQuery{})
			if err != nil || seen.Check != connector.FailedFolder {
				t.Fatal(seen, err)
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

func (l losing) Inspect(ctx context.Context, scope capability.FolderScope) (*capability.FolderInspection, error) {
	if *l.left > 0 {
		*l.left--
		return nil, &rules.Failure{Code: rules.CodeReadFailed, Unknown: true}
	}
	return l.browser.Inspect(ctx, scope)
}

// unchecked is the folders' owner whose check reads nothing in time.
type unchecked struct{ capability.ResumeFolders }

func (unchecked) Verify(context.Context, capability.ResumeVerification) capability.ResumeAnswer {
	return capability.ResumeAnswer{Status: capability.RecordRefused, Code: "WORKSPACE_VERIFICATION_FAILED", Unread: true}
}

// failing is a folder whose volume stops answering when the test says so.
type failing struct {
	repo.Roots
	hangs            *atomic.Bool
	entered, mounted chan struct{}
}

func (f failing) Identity(root string) (authority.RootIdentity, error) {
	if f.hangs.Load() {
		f.entered <- struct{}{}
		<-f.mounted
	}
	return f.Roots.Identity(root)
}

// The look that follows an unread check measures the same folder. It is bounded
// too: the resume goes on to what was queued behind it, and closes.
func TestAMeasurementThatHangsDoesNotHoldTheResume(t *testing.T) {
	ctx := context.Background()
	_, a, _ := checking(t)
	records := app.Folders{Settings: a.owner}
	if marked := records.MarkUnknown(ctx, workspace); marked.Status != capability.RecordDone {
		t.Fatal(marked.Status, marked.Code)
	}
	disk := failing{hangs: &atomic.Bool{}, entered: make(chan struct{}, 1), mounted: make(chan struct{})}
	defer close(disk.mounted)
	bounds := make(chan context.CancelFunc, 16)
	folders, _ := foldersOver(a, func(deps *folderapp.Dependencies) {
		deps.Roots = disk
		// The bound of a folder read ends when the test says so.
		deps.WithTimeout = func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
			if limit != 20*time.Second {
				return context.WithTimeout(ctx, limit)
			}
			bounded, end := context.WithCancel(ctx)
			bounds <- end
			return bounded, end
		}
	})
	resume := resumeapp.New(resumeapp.Dependencies{Records: app.Resumes{Settings: a.owner, Now: time.Now}, Checks: records, Connector: idle{},
		Folders: unchecked{folders}, Desktop: a, Authority: idle{}, Slot: idle{}, Timers: systemclock.System{},
		BuildID: strings.Repeat("a", 64)})
	within, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	launched, err := resume.Launch(within, resumeapp.LaunchCommand{Environment: "preview", BuildEnvironment: "preview",
		PreviousRunClean: true, Settled: true})
	if err != nil || launched.Outcome != resumeapp.Waiting {
		t.Fatal(launched, err)
	}
	<-bounds
	before := a.Current(ctx).Count("revision")
	disk.hangs.Store(true)
	if _, err := resume.Answered(within, resumeapp.AnsweredCommand{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-disk.entered:
	case <-within.Done():
		t.Fatal("the folder was not measured again")
	}
	calledOff := make(chan error, 1)
	go func() {
		_, err := resume.CalledOff(within, resumeapp.CalledOffCommand{})
		calledOff <- err
	}()
	select {
	case end := <-bounds:
		end()
	case <-within.Done():
		t.Fatal("the measurement has no bound")
	}
	if err := <-calledOff; err != nil {
		t.Fatal("what was queued did not run", err)
	}
	view, err := resume.View(within, resumeapp.ViewQuery{})
	if err != nil || view.Check != connector.WaitingFolder || a.Current(ctx).Count("revision") != before {
		t.Fatal(view, err, a.Current(ctx).Count("revision"), before)
	}
	if _, err := resume.Close(within, resumeapp.CloseCommand{}); err != nil {
		t.Fatal("the resume did not close", err)
	}
}
