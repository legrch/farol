package selection

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

type readFixture struct {
	published peer.SelectedPublication
	answer    client.SelectedThread
	deadline  time.Time
	bounded   time.Time
	asked     []bool
	// err and nothing replace the answer, during runs in the read, and lost is what
	// the lease says of itself.
	err, lost      error
	nothing        bool
	during         func()
	leases, checks int
}

func newReadFixture() *readFixture {
	root := task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}
	writer := task.Root{Path: "/fixture/writer", Device: "3", Inode: "4", GitCommonDirectory: "/fixture/project/.git"}
	binding := task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "codex", ProjectID: "project", WorkspaceID: "workspace", Project: root, Writer: writer, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)}
	reference := task.Reference{ThreadID: "thread", TurnID: "turn"}
	return &readFixture{
		published: peer.SelectedPublication{Authority: 1, Binding: binding, Reference: reference},
		answer:    client.SelectedThread{Binding: binding, Reference: reference, Lifecycle: task.Completed, Source: "stored", Snapshot: "non_atomic", ResultEvidence: "provider_history"},
		deadline:  time.Now().Add(time.Hour),
	}
}

func (f *readFixture) owner(context.Context) (peer.SelectedPublication, error) {
	return f.published, nil
}

func (f *readFixture) ReadSelected(ctx context.Context, include bool) (*client.SelectedThread, error) {
	f.bounded, _ = ctx.Deadline()
	f.asked = append(f.asked, include)
	if f.during != nil {
		f.during()
	}
	if f.err != nil || f.nothing {
		return nil, f.err
	}
	out := f.answer
	return &out, nil
}

// granted is a lease that holds, with the deadline of f.
func (f *readFixture) granted(context.Context) (time.Time, func(context.Context) error, error) {
	return f.deadline, func(context.Context) error { return nil }, nil
}

// slotOver is the read of f for the host, sealed to what owner publishes.
func (f *readFixture) slotOver(host string, owner peer.SelectedOwner, lease app.SlotLease) *app.Slot {
	return (&app.HostRead{HostID: host, Reader: f}).Open(context.Background(), app.SlotDependencies{Owner: owner, Lease: lease, WithDeadline: context.WithDeadline})
}

func (f *readFixture) slot(lease app.SlotLease) *app.Slot { return f.slotOver("codex", f.owner, lease) }

// serve opens the server of slot as boot does.
func serve(t *testing.T, slot *app.Slot) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(invocation.Group{
		Register:   func(server *connect.Server) { New(slot).Register(server) },
		Procedures: []string{taskv1connect.SelectionServiceReadProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(Selection(slot) != nil, func() map[string]envelope.Method { return Methods(opened) })}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// An absent or unsealable read registers nothing and names nothing, without an
// error.
func TestNothingIsServedWhereTheReadCannotBeSealed(t *testing.T) {
	f := newReadFixture()
	lease := func(context.Context) (time.Time, func(context.Context) error, error) {
		t.Fatal("an unsealed read admitted a lease")
		return time.Time{}, nil, nil
	}
	unpublished := func(context.Context) (peer.SelectedPublication, error) {
		return peer.SelectedPublication{}, task.ErrUnavailable
	}
	var absent *app.HostRead
	d := app.SlotDependencies{Owner: f.owner, Lease: lease, WithDeadline: context.WithDeadline}
	for name, slot := range map[string]*app.Slot{
		"absent": absent.Open(context.Background(), d), "other host": f.slotOver("other", f.owner, lease),
		"no reader": (&app.HostRead{HostID: "codex"}).Open(context.Background(), d), "unpublished": f.slotOver("codex", unpublished, lease),
	} {
		if methods, selected := serve(t, slot), Selection(slot); len(methods) != 0 || selected != nil {
			t.Fatal(name, methods, selected)
		}
	}
}

func TestTheServerServesTheSealedReadUnderOneLeasePerCall(t *testing.T) {
	f := newReadFixture()
	leases, current := 0, 0
	var refusal error
	slot := f.slot(func(context.Context) (time.Time, func(context.Context) error, error) {
		leases++
		return f.deadline, func(context.Context) error { current++; return nil }, refusal
	})
	methods, selected := serve(t, slot), Selection(slot)
	method := methods["task.codex.selected.read"]
	if selected == nil || *selected != *Selection(f.slot(f.granted)) || len(methods) != 1 || method.Handle == nil || leases != 0 {
		t.Fatal("sealed read", methods, selected, leases)
	}
	for call := 1; call <= 2; call++ {
		out, err := method.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
		if err != nil || out.Status != "ok" || leases != call || current != 2*call || !f.bounded.Equal(f.deadline) {
			t.Fatal("lease", call, out, err, leases, current, f.bounded)
		}
	}
	f.asked, refusal = nil, errors.New("no lease")
	if out, err := method.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" || f.asked != nil {
		t.Fatal("a refused lease reached the reader", out, err, f.asked)
	}
}
