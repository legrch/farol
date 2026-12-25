// A folder on a volume that hangs cannot hold Farol up: the desktop's route over
// the real owners of the authority, the folders, the settings and the
// connector's slot, with a measurement that does not return.
package folder_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	authorityowner "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	authorityroute "github.com/legrch/farol/apps/engine/modules/computer/desktop/authority"
	adapter "github.com/legrch/farol/apps/engine/modules/computer/desktop/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	slots "github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	measure "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

const hungFolder = "00000000-0000-4000-8000-000000000001"

// unmounted measures no folder until it is mounted again.
type unmounted struct {
	measure.Roots
	entered, mounted, returned chan struct{}
}

func (u unmounted) Identity(root string) (authority.RootIdentity, error) {
	u.entered <- struct{}{}
	<-u.mounted
	defer close(u.returned)
	return u.Roots.Identity(root)
}

// first is a state directory that never held an approval.
type first struct{}

func (first) Approved(context.Context) (bool, error) { return false, nil }

// quiet is a desktop with nothing under way, no stop to keep and a connector
// that does not run; its slot is the real one.
type quiet struct {
	capability.ResumeDesktop
	capability.ExecutionConnector
	capability.ExecutionLifecycle
	capability.OriginalStops
	adapter.Records
	slot *slots.Slot
}

func (quiet) Facts() capability.ResumeFacts  { return capability.ResumeFacts{} }
func (quiet) QuietForUpdate() (func(), bool) { return func() {}, true }
func (quiet) Closed() bool                   { return false }
func (quiet) AgentActive() bool              { return false }
func (quiet) SetAgentActive(bool)            {}
func (quiet) Running() bool                  { return false }
func (quiet) Starting() bool                 { return false }
func (quiet) Unresolved() bool               { return false }
func (q quiet) Busy() bool                   { return q.slot.Busy() }
func (q quiet) Claim() (func(), bool)        { return q.slot.Claim() }
func (q quiet) EndChecks()                   { q.slot.EndChecks() }

func (quiet) StopIdle(context.Context) (bool, error)           { return true, nil }
func (quiet) HasUnconfirmedStop(context.Context) (bool, error) { return false, nil }
func (quiet) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}
func (quiet) Missed(context.Context) {}
func (quiet) Stop(context.Context, capability.StoppedPublication) (capability.Recorded, journal.StopSettingsReceipt) {
	panic("nothing runs that a change would stop")
}

func TestAFolderIsRemovedWhileItsCheckHangs(t *testing.T) {
	ctx := context.Background()
	state, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	file, err := store.Open(state)
	must(t, err)
	saved := owner.New(owner.Dependencies{Documents: file, History: first{},
		NewID: func() string { return "00000000-0000-4000-8000-0000000000aa" }})
	_, err = saved.Initialize(ctx, owner.InitializeCommand{})
	must(t, err)
	records := adapter.Records{Settings: saved}
	measured, err := measure.Roots{}.Identity(root)
	must(t, err)
	added := records.Add(ctx, settings.AddCommand{WorkspaceID: hungFolder, Root: root, Label: "Work",
		Home: home, Access: authority.ReadAccess, RootIdentity: &measured})
	if added.Status != capability.RecordDone {
		t.Fatal(added.Status, added.Code)
	}

	disk := unmounted{entered: make(chan struct{}, 1), mounted: make(chan struct{}), returned: make(chan struct{})}
	slot := &slots.Slot{}
	// The bound of the folder reads ends when the test says so.
	bounds := make(chan context.CancelFunc, 1)
	folders := service.New(service.Dependencies{Records: records, Roots: disk, Connector: quiet{slot: slot}, Slot: slot,
		BuildID: buildID, Home: home, Now: func() time.Time { return start }, NewID: adapter.NewID,
		WithTimeout: func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
			if limit != 20*time.Second {
				return context.WithTimeout(ctx, limit)
			}
			bounded, end := context.WithCancel(ctx)
			bounds <- end
			return bounded, end
		}})
	beside := quiet{Records: records, slot: slot}
	document := policy.Document{Owner: saved, Claim: policy.Lifetime()}
	route := authorityroute.Calls{
		Authority: authorityowner.New(authorityowner.Dependencies{Records: beside, Stops: beside, Lifecycle: beside,
			Connector: beside, Desktop: beside}),
		Folders: folders, Settings: document.Applied, Announced: document.Announced, Unchanged: document.Unchanged, Desktop: beside, Slot: slot, Commanded: func(context.Context, bool) {},
		Holds: authorityroute.NewHolds(), NewID: adapter.NewID, State: document.Shown, Claim: document.Claim,
	}
	operations := 0
	change := func(command map[string]any, rest map[string]any) <-chan wire.ComputerAuthorityChanged {
		operations++
		operation := "operation-" + strconv.Itoa(operations)
		text, err := json.Marshal(command)
		must(t, err)
		rest["command"] = string(text)
		body, err := json.Marshal(rest)
		must(t, err)
		answered := make(chan wire.ComputerAuthorityChanged, 1)
		go func() {
			var out wire.ComputerAuthorityChanged
			got, err := route.Methods()["computer.authority.change"].Handle(ctx, envelope.Request{OperationID: operation, Body: body})
			if err != nil || got.Status != "ok" || json.Unmarshal(got.Data, &out) != nil {
				t.Error(got, err)
			}
			answered <- out
		}()
		return answered
	}
	verify := func() <-chan wire.ComputerAuthorityChanged {
		return change(map[string]any{"kind": "computer.verify-workspace", "workspaceId": hungFolder},
			map[string]any{"verify": map[string]any{"workspaceId": hungFolder}})
	}
	remove := func() <-chan wire.ComputerAuthorityChanged {
		return change(map[string]any{"kind": "computer.remove-workspace", "workspaceId": hungFolder},
			map[string]any{"change": map[string]any{"kind": "remove", "now": "2026-10-04T09:00:00.000Z",
				"input": `{"workspaceId":"` + hungFolder + `"}`}})
	}
	expect := func(answered <-chan wire.ComputerAuthorityChanged, status, code string) {
		t.Helper()
		select {
		case got := <-answered:
			given := ""
			if got.Code != nil {
				given = *got.Code
			}
			if got.Status != status || given != code {
				t.Fatalf("answered %s %q, want %s %q", got.Status, given, status, code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
		}
	}
	mounted := false
	mount := func() {
		if !mounted {
			mounted = true
			close(disk.mounted)
		}
	}
	defer mount()

	checking := verify()
	select {
	case <-disk.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the folder was not measured")
	}
	// While the check is within its bound it holds the authority.
	expect(remove(), "refused", "AUTHORITY_CHANGE_IN_PROGRESS")
	(<-bounds)()
	expect(checking, "refused", "WORKSPACE_VERIFICATION_FAILED")
	if slot.Busy() {
		t.Fatal("the slot is still held")
	}
	// The measurement still hangs, and the folder can be removed.
	expect(remove(), "done", "")
	current := records.Current(ctx)
	read, err := settings.Read(current)
	must(t, err)
	if len(read.Computer.Workspaces) != 0 {
		t.Fatal("still approved")
	}
	// What the measurement finds in the end changes nothing.
	mount()
	select {
	case <-disk.returned:
	case <-time.After(5 * time.Second):
		t.Fatal("the measurement did not return")
	}
	if after := records.Current(ctx); after.Count("revision") != current.Count("revision") {
		t.Fatal("written afterwards")
	}
}
