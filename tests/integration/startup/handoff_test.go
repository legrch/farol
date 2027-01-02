//go:build unix

package startup_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	launchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/role"
)

var ownerMethods = []string{"task.owner.list", "task.owner.release", "task.owner.stop"}

// selected is a launch with a Codex host slot.
func selected(t *testing.T, started nativeLaunch) nativeLaunch {
	t.Helper()
	temporary := filepath.Join(started.Profile.Root, "tmp")
	if err := os.Mkdir(temporary, 0o700); err != nil {
		t.Fatal(err)
	}
	started.CodexRead = &launchcli.Read{
		HostID:      "codex",
		TrustedTemp: temporary,
	}
	return started
}

// A launch that selected a Codex host slot adds the owner's methods to the host
// pipe and no method of the connector.
func TestACodexSlotAddsTheOwnersMethodsAndNoneOfTheConnector(t *testing.T) {
	want := slices.Sorted(slices.Values(slices.Concat(retiringMethods, ownerMethods)))
	started := launchFixture(t, true)
	started.HostLifetimeID, started.ChildLaunchID, started.SettingsMutations = "host-1", "child-1", true
	if got, _ := registeredMethods(t, selected(t, started)); !slices.Equal(got, want) {
		t.Fatal("registered", got)
	}
}

// Composing the handoff of a launch starts and writes nothing: the account's
// home, the scratch parent and the agents' work folder stay as they were.
func TestComposingTheHandoffStartsNothing(t *testing.T) {
	started := launchFixture(t, false)
	started.Home = filepath.Join(started.Profile.Root, "account")
	if err := os.Mkdir(started.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	started = selected(t, started)
	if names, _ := registeredMethods(t, started); !slices.Contains(names, "task.owner.list") {
		t.Fatal("no handoff was composed")
	}
	for _, folder := range []string{started.Home, started.CodexRead.TrustedTemp} {
		if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
			t.Fatal(folder, entries, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(started.StateDirectory, "codex-agent")); !os.IsNotExist(err) {
		t.Fatal("the agents' work folder", err)
	}
}

// The owner lists and stops on the host pipe in a launch that granted the
// connector nothing, and a retirement ends what only the owner opened.
func TestTheOwnersCallsNeedNoRightAndEndWithTheRun(t *testing.T) {
	started := role.First(t)
	temporary := filepath.Join(started.Profile.Root, "tmp")
	if err := os.Mkdir(temporary, 0o700); err != nil {
		t.Fatal(err)
	}
	started.CodexRead = &launchcli.Read{
		HostID:      "codex",
		TrustedTemp: temporary,
	}
	runtime := role.Start(t, started, role.Generation)
	if out := runtime.Call(t, "task.owner.list", "", struct{}{}); out.Status != "ok" || string(out.Data) != `{"rows":[]}` {
		t.Fatal("list", out.Status, out.Code, string(out.Data))
	}
	press := wire.TaskHandoffStop{
		TaskId:         "t-000000000000000000000000",
		DispatchId:     "dispatch",
		DeadlineMillis: strconv.FormatInt(time.Now().Add(15*time.Second).UnixMilli(), 10),
	}
	if out := runtime.Call(t, "task.owner.stop", "press", press); out.Status != "refused" || out.Code != domain.ErrNotFound.Error() {
		t.Fatal("stop", out.Status, out.Code)
	}
	prepared := role.Data[wire.CoreRetirementPrepared](t, runtime.Prepare(t, "handoff-1"))
	if out := runtime.Call(t, "task.owner.list", "", struct{}{}); out.Status != "unavailable" {
		t.Fatal("answered after the end", out.Status, out.Code)
	}
	role.Data[wire.CoreRetirementAcknowledged](t, runtime.Acknowledge(t, prepared.HandoffId, prepared.ReceiptDigest))
}

// The rights of a connector's slot decide which methods it has: sight alone only
// reads, and control adds the changes.
func TestTheRightsOfASlotDecideItsHandoffMethods(t *testing.T) {
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.operation", "task.handoff.result", "task.handoff.status"}
	for name, c := range map[string]struct {
		rights task.HandoffRights
		want   []string
	}{
		"off":           {},
		"create alone":  {rights: task.HandoffRights{Create: true}},
		"control alone": {rights: task.HandoffRights{Control: true}},
		"see":           {task.HandoffRights{See: true}, reads},
		"start": {task.HandoffRights{
			See:    true,
			Create: true,
		}, append([]string{"task.handoff.create"}, reads...)},
		"control": {task.HandoffRights{
			See:     true,
			Control: true,
		}, append([]string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"}, reads...)},
	} {
		t.Run(name, func(t *testing.T) {
			methods, err := invocation.Open(container.HandoffCalls(handoffsvc.New(unasked(c.rights))))
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Sorted(maps.Keys(methods)); !slices.Equal(got, slices.Sorted(slices.Values(c.want))) {
				t.Fatal("served", got)
			}
		})
	}
}

// lent is the access to a slot, each answer of which a case may replace.
type lent struct {
	admit     func(context.Context, publication.AgentProject) (bool, error)
	read      func(context.Context) (*capabilityport.HandoffLease, error)
	write     func(context.Context) (*capabilityport.HandoffLease, error)
	published func(context.Context) error
	stopped   func(context.Context) func(context.Context) bool
}

func (l *lent) AdmitProject(ctx context.Context, project publication.AgentProject) (bool, error) {
	return l.admit(ctx, project)
}

func (l *lent) LendRead(ctx context.Context) (*capabilityport.HandoffLease, error) {
	return l.read(ctx)
}

func (l *lent) LendWrite(ctx context.Context) (*capabilityport.HandoffLease, error) {
	return l.write(ctx)
}

func (l *lent) Published(ctx context.Context) error {
	return l.published(ctx)
}

func (l *lent) Stopped(call context.Context) func(context.Context) bool {
	return l.stopped(call)
}

// unasked is a whole composition of the handoff's service that nothing is asked
// of: its methods are registered and never called.
func unasked(rights task.HandoffRights) (handoffsvc.Deps, capabilityport.HandoffSlot) {
	lease := func(context.Context) (*capabilityport.HandoffLease, error) {
		return nil, domain.ErrUnavailable
	}
	served := handoffsvc.Deps{
		Rights: rights,
		Run: struct {
			capabilityport.HandoffRun
		}{},
		Grants: struct {
			capabilityport.HandoffGrants
		}{},
		Budget: struct {
			capabilityport.Budget
		}{},
		Revisions: struct {
			clientport.Revisions
		}{},
		Clock:     systemclock.System{},
		Deadlines: systemclock.System{},
	}
	return served, capabilityport.HandoffSlot{
		Client: task.ChatGPT,
		Access: &lent{
			admit:     func(context.Context, publication.AgentProject) (bool, error) { return false, domain.ErrUnavailable },
			read:      lease,
			write:     lease,
			published: func(context.Context) error { return nil },
			stopped:   func(context.Context) func(context.Context) bool { return nil },
		},
	}
}
