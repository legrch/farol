// A folder on a volume that hangs cannot hold Farol up: the desktop's route over
// the real owners of the authority, the folders, the settings and the
// connector's slot, with a measurement that does not return.
package folder_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

const hungFolder = "00000000-0000-4000-8000-000000000001"

// unmounted measures no folder until it is mounted again.
type unmounted struct {
	folderrepo.Roots
	entered  chan struct{}
	mounted  chan struct{}
	returned chan struct{}
}

func (u unmounted) IdentifyRoot(root string) (authority.RootIdentity, error) {
	u.entered <- struct{}{}
	<-u.mounted
	defer close(u.returned)
	return u.Roots.IdentifyRoot(root)
}

// first is a state directory that never held an approval.
type first struct{}

func (first) HasApproval(context.Context) (bool, error) { return false, nil }

// quiet is a desktop with nothing under way, no stop to keep and a connector
// that does not run; its slot is the real one.
type quiet struct {
	capabilityport.AuthorityStarts
	capabilityport.ExecutionLifecycle
	capabilityport.OriginalStops
	*settingscap.Capability
	s *slotcap.Capability
}

func (quiet) Facts() host.Facts              { return host.Facts{} }
func (quiet) QuietForUpdate() (func(), bool) { return func() {}, true }
func (quiet) Running() bool                  { return false }
func (quiet) State() connector.Process       { return connector.Process{} }
func (quiet) Binding() *identity.Binding     { return nil }

func (quiet) StopIdle(context.Context) (bool, error)           { return true, nil }
func (quiet) HasUnconfirmedStop(context.Context) (bool, error) { return false, nil }
func (quiet) Status(context.Context) (journal.StopLedger, error) {
	return journal.StopLedger{}, nil
}
func (quiet) Miss(context.Context) {}
func (quiet) RecordStop(context.Context, capabilityport.AuthorityRecordsStopParams) *capabilityport.AuthorityRecordsStopResult {
	panic("nothing runs that a change would stop")
}

func TestAFolderIsRemovedWhileItsCheckHangs(t *testing.T) {
	ctx := context.Background()
	state, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	file, err := settingsrepo.Open(state)
	must(t, err)
	saved := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   buildID,
		Documents: file,
		History:   first{},
		IDs:       fixtureIDs(func() string { return "00000000-0000-4000-8000-0000000000aa" }),
	}))
	_ = saved.Initialize(ctx, false)
	must(t, err)
	records := saved
	measured, err := folderrepo.Roots{}.IdentifyRoot(root)
	must(t, err)
	added := records.Record(ctx, request.Added(settings.AddCommand{
		WorkspaceID:  hungFolder,
		Root:         root,
		Label:        "Work",
		Home:         home,
		Access:       authority.ReadAccess,
		RootIdentity: &measured,
	}))
	if added.Status != connector.RecordDone {
		t.Fatal(added.Status, added.Code)
	}

	disk := unmounted{
		entered:  make(chan struct{}, 1),
		mounted:  make(chan struct{}),
		returned: make(chan struct{}),
	}
	s := slotcap.New(&sync.Mutex{})
	// The bound of the folder reads ends when the test says so.
	bounds := make(chan context.CancelFunc, 1)
	folders := foldercap.New(foldercap.Deps{
		Records:   records,
		Roots:     disk,
		Connector: quiet{s: s},
		Slot:      s,
		BuildID:   buildID,
		Home:      home,
		Now:       func() time.Time { return start },
		IDs:       fixtureIDs(profile.NewID),
		Deadlines: hungTimeout(func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
			if limit != 20*time.Second {
				return context.WithTimeout(ctx, limit)
			}
			bounded, end := context.WithCancel(ctx)
			bounds <- end
			return bounded, end
		}),
	})
	beside := quiet{
		Capability: records,
		s:          s,
	}
	route, err := invocation.Open(container.AuthorityCalls(authoritycap.New(authoritycap.Deps{
		Records:   beside,
		Stops:     beside,
		Lifecycle: beside,
		Starts:    beside,
		Session:   beside,
		Slot:      s,
		Reservation: reservationcap.New(reservationcap.Deps{
			Desktop: beside,
			Slot:    s,
			Stops:   beside,
			Starts:  beside,
		}),
		Resume:     idleEvents{},
		Desktop:    beside,
		Folders:    folders,
		Connection: idleEvents{},
	}), authoritysvc.New(authoritysvc.Deps{
		Desktop: beside,
		Slot:    s,
	}), settingsrpc.New(saved).Shown, invocation.Claims()))
	must(t, err)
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
			got, err := route["computer.authority.change"].Handle(ctx, envelope.Request{
				OperationID: operation,
				Body:        body,
			})
			if err != nil || got.Status != "ok" || json.Unmarshal(got.Data, &out) != nil {
				t.Error(got, err)
			}
			answered <- out
		}()
		return answered
	}
	verify := func() <-chan wire.ComputerAuthorityChanged {
		return change(map[string]any{
			"kind":        "computer.verify-workspace",
			"workspaceId": hungFolder,
		},
			map[string]any{"verify": map[string]any{"workspaceId": hungFolder}})
	}
	remove := func() <-chan wire.ComputerAuthorityChanged {
		return change(map[string]any{
			"kind":        "computer.remove-workspace",
			"workspaceId": hungFolder,
		},
			map[string]any{"change": map[string]any{
				"kind":  "remove",
				"now":   "2026-10-04T09:00:00.000Z",
				"input": `{"workspaceId":"` + hungFolder + `"}`,
			}})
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
	if s.Busy() {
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

type fixtureIDs func() string

func (f fixtureIDs) NewID() string {
	return f()
}

type idleEvents struct{}

func (idleEvents) Ended(bool) {}

func (idleEvents) Moved() {}

func (idleEvents) Observed(string) {}

func (idleEvents) Commanded(context.Context, capabilityport.CommandedParams) {}

type hungTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f hungTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (hungTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
