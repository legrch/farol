package resume

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	authorityapp "github.com/legrch/farol/modules/computer/app/services/authority"
	folderapp "github.com/legrch/farol/modules/computer/app/services/folder"
	app "github.com/legrch/farol/modules/computer/app/services/settings"
	"github.com/legrch/farol/modules/computer/desktop/folder"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/document"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/domain/settings"
	repo "github.com/legrch/farol/modules/computer/infra/repos/folder"
)

const workspace = "00000000-0000-4000-8000-000000000002"

// around is what stands beside the two real owners of a folder check: the
// desktop's facts, the connector, the stop journal, the lifecycle and the read
// of the folder.
type around struct {
	owner                         *app.Service
	root                          string
	facts                         capability.ResumeFacts
	slot, running, agent, pending bool
	lifecycle                     error
	measured                      authority.RootIdentity
	asked                         []string
	revision                      uint64
}

func (a *around) Facts() capability.ResumeFacts { return a.facts }
func (a *around) Changed()                      {}

type slot struct{ a *around }

func (s slot) Held() bool           { return s.a.slot }
func (s slot) Hold() (func(), bool) { return func() {}, !s.a.slot }

// The authority's ports.
func (a *around) Current(ctx context.Context) *document.Object {
	return folder.Records{Settings: a.owner}.Current(ctx)
}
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
func (l lifecycle) BeginStop(context.Context) error {
	l.a.asked = append(l.a.asked, "begin")
	return l.a.lifecycle
}
func (l lifecycle) WaitForStop(context.Context) error { return nil }
func (l lifecycle) ConfirmStop(context.Context) error {
	l.a.asked = append(l.a.asked, "confirm")
	return nil
}
func (l lifecycle) ConfirmedStop() (capability.ConfirmedStop, bool) {
	return capability.ConfirmedStop{}, false
}

type connectorOwner struct {
	capability.ExecutionConnector
	a *around
}

func (c connectorOwner) Running() bool  { return c.a.running }
func (c connectorOwner) Busy() bool     { return false }
func (c connectorOwner) Starting() bool { return false }

type admissions struct{ a *around }

func (d admissions) Closed() bool        { return false }
func (d admissions) AgentActive() bool   { return d.a.agent }
func (d admissions) SetAgentActive(bool) {}

// The folder owner's ports.
type browser struct {
	capability.FolderBrowser
	a *around
}

func (b browser) Inspect(context.Context, capability.FolderScope) (*capability.FolderInspection, error) {
	b.a.asked = append(b.a.asked, "inspect")
	return &capability.FolderInspection{Root: capability.FolderRoot{
		Path: b.a.root, Device: b.a.measured.Device, Inode: b.a.measured.Inode}}, nil
}

type unused struct{}

func (unused) Running() bool { return false }

// checking is both real owners over a settings file in memory and a real folder
// of this test, which the settings approve and have not checked.
func checking(t *testing.T) (Folders, *around, *authorityapp.Service) {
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
	owner := app.New(app.Dependencies{Documents: &memory{}, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
	if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	records := folder.Records{Settings: owner}
	added := records.Add(ctx, settings.AddCommand{WorkspaceID: workspace, Root: root, Label: "Work",
		Home: "/nonexistent-home", Access: authority.ReadAccess, RootIdentity: &measured})
	if added.Status != capability.RecordDone {
		t.Fatal(added.Status, added.Code)
	}
	a := &around{owner: owner, root: root, measured: measured, revision: added.Document.Count("revision")}
	folders := folderapp.New(folderapp.Dependencies{Records: records, Roots: repo.Roots{}, Browser: browser{a: a},
		Connector: unused{}, BuildID: strings.Repeat("a", 64), Home: "/nonexistent-home",
		Now:         func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) },
		WithTimeout: context.WithTimeout})
	admit := authorityapp.New(authorityapp.Dependencies{Records: a, Stops: a, Lifecycle: lifecycle{a},
		Connector: connectorOwner{a: a}, Desktop: admissions{a}})
	return Folders{Authority: admit, Folders: folders, Desktop: a, Slot: slot{a}}, a, admit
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
		"pending stop": {func(a *around, _ *authorityapp.Service) { a.pending = true }, "AUTHORITY_CHANGE_IN_PROGRESS"},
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
	a.slot = true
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
