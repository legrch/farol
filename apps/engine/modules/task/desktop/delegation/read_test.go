package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type readFixture struct {
	published peer.SelectedPublication
	answer    client.SelectedThread
	deadline  time.Time
	bounded   time.Time
	asked     []bool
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
	out := f.answer
	return &out, nil
}

func (f *readFixture) admit(context.Context) (peer.SelectedLease, error) {
	return peer.SelectedLease{Deadline: f.deadline, Current: func(context.Context) error { return nil }}, nil
}

func (f *readFixture) seal(t *testing.T) *SealedRead {
	t.Helper()
	sealed, err := SealRead(context.Background(), "codex", f, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func TestSealReadNamesEveryBindingFieldOrNothing(t *testing.T) {
	f := newReadFixture()
	want := wire.TaskSelectedCodexReadSelection{Binding: wire.TaskBinding{Provider: "codex", ProfileId: "profile", HostId: "codex", ProjectId: "project", WorkspaceId: "workspace",
		Project:    wire.TaskRoot{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"},
		Writer:     wire.TaskRoot{Path: "/fixture/writer", Device: "3", Inode: "4", GitCommonDirectory: "/fixture/project/.git"},
		ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)},
		Reference: wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}}
	if got := f.seal(t).Selection(); got != want {
		t.Fatal(got)
	}
	for name, change := range map[string]func(*readFixture){
		"unnameable": func(f *readFixture) { f.published.Reference.ThreadID = "" },
		"provider":   func(f *readFixture) { f.published.Binding.Provider = task.Claude },
	} {
		f := newReadFixture()
		change(f)
		if sealed, err := SealRead(context.Background(), "codex", f, f.owner); sealed != nil || err != task.ErrUnavailable {
			t.Fatal(name, sealed, err)
		}
	}
	if sealed, err := SealRead(context.Background(), "other", f, f.owner); sealed != nil || err != task.ErrUnavailable {
		t.Fatal(sealed, err)
	}
}

func TestSealedReadMethodRefusesBeforeAdmissionAndBoundsTheRead(t *testing.T) {
	f := newReadFixture()
	sealed := f.seal(t)
	admitted := 0
	method := sealed.Method(func(ctx context.Context) (peer.SelectedLease, error) {
		admitted++
		return f.admit(ctx)
	})
	call := func(request envelope.Request) *envelope.Outcome {
		t.Helper()
		out, err := method.Handle(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, request := range []envelope.Request{
		{OperationID: "effect", Body: []byte(`{}`)},
		{Body: []byte(`{"threadId":"other"}`)},
		{Body: []byte(`{"includeResult":true,"includeResult":false}`)},
		{Body: []byte(`{"includeResult":null}`)},
	} {
		if out := call(request); out.Status != "refused" || out.Code != "TASK_INPUT_INVALID" || admitted != 0 {
			t.Fatal(string(request.Body), out, admitted)
		}
	}
	for body, include := range map[string]bool{`{}`: false, `{"includeResult":true}`: true} {
		f.asked = nil
		out := call(envelope.Request{Body: []byte(body)})
		var got wire.TaskSelectedCodexReadResponse
		if out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || got.Selection != sealed.Selection() || got.Lifecycle != "completed" || got.ResultEvidence != "provider_history" {
			t.Fatal(out)
		}
		if len(f.asked) != 1 || f.asked[0] != include || !f.bounded.Equal(f.deadline) {
			t.Fatal("request or lease deadline lost", f.asked, f.bounded)
		}
	}
	f.answer.Snapshot = "atomic"
	if out := call(envelope.Request{Body: []byte(`{}`)}); out.Status != "unknown" || out.Code != "TASK_OBSERVATION_UNKNOWN" || out.Data != nil {
		t.Fatal("unnameable answer disclosed", out)
	}
	refused := sealed.Method(func(context.Context) (peer.SelectedLease, error) {
		return peer.SelectedLease{}, errors.New("no lease")
	})
	f.asked = nil
	if out, err := refused.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" || f.asked != nil {
		t.Fatal(out, err, f.asked)
	}
}

// An absent or unsealable read registers nothing and names nothing, without an
// error.
func TestHostReadRegistersNothingWhenItCannotBeSealed(t *testing.T) {
	f := newReadFixture()
	lease := func(context.Context) (time.Time, func(context.Context) error, error) {
		t.Fatal("an unsealed read admitted a lease")
		return time.Time{}, nil, nil
	}
	var absent *HostRead
	for name, read := range map[string]*HostRead{"absent": absent, "other host": {HostID: "other", Reader: f}, "no reader": {HostID: "codex"}} {
		if methods, selected := read.Methods(context.Background(), f.owner, lease); methods != nil || selected != nil {
			t.Fatal(name, methods, selected)
		}
	}
	unpublished := func(context.Context) (peer.SelectedPublication, error) {
		return peer.SelectedPublication{}, task.ErrUnavailable
	}
	if methods, selected := (&HostRead{HostID: "codex", Reader: f}).Methods(context.Background(), unpublished, lease); methods != nil || selected != nil {
		t.Fatal("unpublished", methods, selected)
	}
}

func TestHostReadServesTheSealedReadUnderOneLeasePerCall(t *testing.T) {
	f := newReadFixture()
	leases, current := 0, 0
	var refusal error
	methods, selected := (&HostRead{HostID: "codex", Reader: f}).Methods(context.Background(), f.owner, func(context.Context) (time.Time, func(context.Context) error, error) {
		leases++
		return f.deadline, func(context.Context) error { current++; return nil }, refusal
	})
	method := methods["task.codex.selected.read"]
	if selected == nil || *selected != f.seal(t).Selection() || len(methods) != 1 || method.Handle == nil || leases != 0 {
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
