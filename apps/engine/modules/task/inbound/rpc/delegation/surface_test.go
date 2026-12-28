package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The profile's turn selection is opaque to the surface; a name stands for it.
type surfaceTestProfile struct {
	closed     error
	refused    error
	ingress    *Ingress
	inputs     []string
	afterwards func()
}

func (p *surfaceTestProfile) Available(context.Context) error { return p.closed }
func (p *surfaceTestProfile) SelectCodex(_ context.Context, input string) (*Ingress, error) {
	p.inputs = append(p.inputs, input)
	if p.afterwards != nil {
		p.afterwards()
	}
	return p.ingress, p.refused
}

func surfaceTestBody(t *testing.T, handle string, request any, deadline string) string {
	t.Helper()
	body := map[string]any{"handleId": handle}
	if request != nil {
		body["request"] = request
	}
	if deadline != "" {
		body["deadlineMillis"] = deadline
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSurfaceRetainsOnlyWhatAnAvailableProfileSelected(t *testing.T) {
	ctx := context.Background()
	closed := errors.New("closed")
	for _, profile := range []Profile[string]{nil, &surfaceTestProfile{closed: closed}} {
		s, err := NewSurface(profile, map[string]*Ingress{})
		if s != nil {
			t.Fatal("surface without an available profile")
		}
		delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	if s, err := NewSurface[string](&surfaceTestProfile{}, nil); s != nil {
		t.Fatal("surface without its address map")
	} else {
		delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	empty := map[string]*Ingress{}
	if s, err := NewSurface[string](&surfaceTestProfile{}, empty); err != nil {
		t.Fatal(err)
	} else {
		_, err = s.SelectCodex(ctx, "nothing selected")
		delegationTestComposed(t, err, "TASK_RUNTIME_UNAVAILABLE")
		if len(empty) != 0 {
			t.Fatal("an empty selection kept an address", empty)
		}
	}
	var absent *Surface[string]
	if absent.Composed() || (&Surface[string]{}).Composed() {
		t.Fatal("nil surface advertised methods")
	}
	_, err := absent.SelectCodex(ctx, "turn")
	delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")

	profile := &surfaceTestProfile{ingress: &Ingress{}}
	handles := map[string]*Ingress{}
	s, err := NewSurface[string](profile, handles)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(ctx, "first")
	if err != nil || !envelope.ValidID(h.HandleId) || handles[h.HandleId] != profile.ingress || profile.inputs[0] != "first" {
		t.Fatal(h, err)
	}
	profile.refused = errors.New("selection refused")
	if h, err := s.SelectCodex(ctx, "refused"); h != nil || err != profile.refused || len(handles) != 1 {
		t.Fatal("selection refusal replaced", h, err)
	}
	profile.refused = nil
	for n := len(handles); n < 4095; n++ {
		handles[strconv.Itoa(n)] = nil
	}
	if _, err = s.SelectCodex(ctx, "last"); err != nil {
		t.Fatal("last address refused", err)
	}
	h, err = s.SelectCodex(ctx, "beyond")
	if h != nil || len(handles) != 4096 {
		t.Fatal("address bound exceeded", h)
	}
	delegationTestComposed(t, err, "TASK_RUNTIME_UNAVAILABLE")
	clear(handles)
	profile.afterwards = func() { profile.closed = closed }
	h, err = s.SelectCodex(ctx, "late")
	if h != nil || len(handles) != 0 {
		t.Fatal("closed profile published a late selection", h)
	}
	delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	before := len(profile.inputs)
	_, err = s.SelectCodex(ctx, "closed")
	delegationTestComposed(t, err, "TASK_RUNTIME_OWNER_UNAVAILABLE")
	if len(profile.inputs) != before {
		t.Fatal("closed profile was asked to select")
	}
}

func TestSurfaceRoutesAnAddressToItsFacade(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	profile := &surfaceTestProfile{ingress: delegationTestNew(t, f.selected(t, 1))}
	s, err := NewSurface[string](profile, map[string]*Ingress{})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SelectCodex(context.Background(), "turn")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Composed() {
		t.Fatal("a composed surface serves nothing")
	}
	methods := opened(t, s)
	if len(methods) != 10 {
		t.Fatal("method set changed", len(methods))
	}
	var resolution wire.TaskResolution
	delegationTestData(t, delegationTestCall(t, methods, "task.resolve", "", surfaceTestBody(t, h.HandleId, nil, "")), "TaskResolution", &resolution)
	if out := delegationTestCall(t, methods, "task.resolve", "", surfaceTestBody(t, "missing", nil, "")); out.Status != "refused" || out.Code != "TASK_NOT_FOUND" {
		t.Fatal("unknown address", out)
	}
	create := wire.TaskCreate{Message: "first"}
	for _, deadline := range []string{"0", strconv.FormatInt(time.Now().Add(31*time.Second).UnixMilli(), 10)} {
		if out := delegationTestCall(t, methods, "task.create", "create", surfaceTestBody(t, h.HandleId, create, deadline)); out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal("deadline accepted", deadline, out)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	deadline := time.Now().Add(29 * time.Second).Truncate(time.Millisecond)
	body := surfaceTestBody(t, h.HandleId, create, strconv.FormatInt(deadline.UnixMilli(), 10))
	out, err := methods["task.create"].Handle(cancelled, envelope.Request{RequestID: "request", OperationID: "create", Body: json.RawMessage(body)})
	if err != nil || out.Status != "unknown" || out.Code != "TASK_REQUEST_CANCELLED" || len(f.provider.dispatched) != 0 {
		t.Fatal("cancellation became a refusal", out, err)
	}
	var mutation wire.TaskMutation
	delegationTestData(t, delegationTestCall(t, methods, "task.create", "create", body), "TaskMutation", &mutation)
	// The queued request's absolute deadline reaches the provider context.
	if got, ok := f.provider.contexts[0].Deadline(); !ok || !got.Equal(deadline) {
		t.Fatal("effect budget lost", got, deadline)
	}
	profile.closed = errors.New("closed")
	if out := delegationTestCall(t, methods, "task.resolve", "", surfaceTestBody(t, h.HandleId, nil, "")); out.Status != "unavailable" || out.Code != "TASK_RUNTIME_OWNER_UNAVAILABLE" {
		t.Fatal("closed profile exposed facade", out)
	}
}
