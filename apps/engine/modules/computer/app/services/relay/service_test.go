package relay

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

var (
	errUnavailable = errors.New("unavailable")
	errInvalid     = errors.New("invalid")
)

// gate records whether it is held and refuses a second holder.
type gate struct{ held bool }

func (g *gate) Lock() {
	if g.held {
		panic("gate held twice")
	}
	g.held = true
}
func (g *gate) Unlock() { g.held = false }

// world is every port of one Service; trace records each effect in order.
type world struct {
	t     *testing.T
	trace []string
	// table, effects and state are the gates.
	table, effects, state gate

	approval    authority.Approval
	clock       port.Clock
	publication repo.PublicationIdentity

	retiring, unknown, unpublished bool
	withdrawing                    bool
	inactive                       []bool
	activateErr                    error
	poisoned                       int

	statuses     []repo.ApprovalStatus
	statusErr    []error
	admitErr     error
	admitUnknown bool
	admitChange  func(*authority.Participant)
	admitted     []authority.Admission

	checks                           []error
	guardErr, openErr, routeErr      error
	selectErr, correlateErr, readErr error
	beginErr, returnErr, claimErr    error
	mutationErr, selectionErr        error
	executeErr, verifyErr, sealErr   error
	observeErr, statusOutage         error
	identifiers                      int
	content                          *capability.RelayContent
	phase, published                 string
	conversation                     string
	binding                          peer.IntentBinding
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, conversation: "one", phase: "completed", published: "durable"}
	w.clock = w
	w.publication = repo.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	w.approval = authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: time.UnixMilli(1900000000000).Add(time.Hour)}
	w.statuses = []repo.ApprovalStatus{{Revision: 1, Generation: 3, ApprovalPresent: true}, {Revision: 2, Generation: 3, ApprovalPresent: true}}
	w.binding = peer.IntentBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "turn-operation", TurnGeneration: 4}
	return w
}

// step records one effect; no effect may run under the table gate.
func (w *world) step(name string) {
	if w.table.held {
		w.t.Error("table gate held across", name)
	}
	w.trace = append(w.trace, name)
}

func (w *world) deps() Dependencies {
	return Dependencies{Table: &w.table, Effects: &w.effects, State: &w.state, Root: w, Store: w,
		Claim:    func(string) error { w.step("claim"); return w.claimErr },
		Identity: func() repo.PublicationIdentity { return w.publication },
		Clock:    func() port.Clock { return w.clock },
		Narrow: func(a authority.Approval, ids []string, _ func(string) bool, _ func() error) (authority.Policy, error) {
			w.step("narrow")
			policy := authority.Policy{Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: a.ExpiresAt}
			for _, id := range ids {
				policy.Workspaces = append(policy.Workspaces, authority.Scope{WorkspaceID: id, Root: "/disposable", Mode: authority.Subtree, Access: authority.ReadAccess})
			}
			return policy, nil
		},
		Same:        reflect.DeepEqual,
		NewID:       func() (string, error) { w.identifiers++; return "id", nil },
		ValidID:     func(v string) bool { return v != "" },
		Unavailable: func() error { return errUnavailable }, Invalid: func() error { return errInvalid },
		Chat: w, Routes: func(_ peer.CurrentTaskAdmission, p authority.Participant, _ authority.Approval) (capability.RelayRoute, error) {
			w.step("route")
			if w.routeErr != nil {
				return nil, w.routeErr
			}
			return &route{w: w, participant: p}, nil
		},
		Mutations: capability.RelayMutations{Repository: repository{}, Native: native{}, Digester: digester{}},
	}
}

func (w *world) service() *Service {
	s, err := New(w.deps())
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *world) Now() time.Time { return time.UnixMilli(1900000000000) }

// Root.
func (w *world) Known() (p connector.Publication, a authority.Approval, ok bool) {
	if !w.state.held || !w.effects.held {
		w.t.Error("record read outside its gates")
	}
	w.step("known")
	return connector.Publication{Fence: "7", StoreRevision: "1"}, w.approval.Clone(), !w.unpublished
}
func (w *world) Unknown() bool     { return w.unknown }
func (w *world) Withdrawing() bool { return w.withdrawing }
func (w *world) Retiring() bool    { w.step("retiring"); return w.retiring }
func (w *world) Inactive(fence uint64) bool {
	w.step("inactive")
	if len(w.inactive) == 0 {
		return fence == 7
	}
	out := w.inactive[0]
	w.inactive = w.inactive[1:]
	return out
}
func (w *world) Active(uint64) bool { return false }
func (w *world) Admission(_ uint64, current peer.CurrentTaskAdmission) peer.CurrentTaskAdmission {
	return current
}
func (w *world) Commit(uint64, bool, func()) error { return nil }
func (w *world) Poison()                           { w.poisoned++; w.step("poison") }
func (w *world) Activate(fence uint64) error {
	if fence != 7 || !w.effects.held {
		w.t.Error("activation of another fence or outside effects", fence)
	}
	w.step("activate")
	return w.activateErr
}

// Store.
func (w *world) Status(context.Context) (repo.ApprovalStatus, error) {
	w.step("status")
	var err error
	if len(w.statusErr) > 0 {
		err, w.statusErr = w.statusErr[0], w.statusErr[1:]
	}
	if len(w.statuses) == 0 {
		return repo.ApprovalStatus{}, errors.New("no status")
	}
	out := w.statuses[0]
	w.statuses = w.statuses[1:]
	return out, err
}
func (w *world) Admit(_ context.Context, revision uint64, in authority.Admission, who authority.ParticipantAdmission) (*authority.Participant, error) {
	w.step("admit")
	if revision != 1 {
		w.t.Error("admitted at another revision", revision)
	}
	w.admitted = append(w.admitted, in)
	if w.admitErr != nil {
		return nil, w.admitErr
	}
	grant, err := authority.Derive(w.approval, in, w.Now())
	if err != nil {
		return nil, err
	}
	out, err := authority.Create(*grant, who)
	if err != nil {
		return nil, err
	}
	if w.admitChange != nil {
		w.admitChange(out)
	}
	return out, nil
}
func (w *world) OutcomeUnknown(error) bool { return w.admitUnknown }

// Chat.
func (w *world) Select(handle string) (peer.RelayTurn, error) {
	w.step("select")
	if w.selectErr != nil {
		return nil, w.selectErr
	}
	return &chatTurn{w: w, conversation: w.conversation, binding: w.binding}, nil
}

type chatTurn struct {
	w            *world
	conversation string
	binding      peer.IntentBinding
}

func (c *chatTurn) Conversation() peer.RelayConversation { return c.conversation }
func (c *chatTurn) Binding() peer.IntentBinding          { return c.binding }
func (c *chatTurn) Correlate(context.Context) (peer.RelayCorrelation, error) {
	c.w.step("correlate")
	return correlation(c.binding), c.w.correlateErr
}
func (c *chatTurn) Open() (peer.RelayAdmission, error) {
	c.w.step("open")
	return &admission{c.w}, c.w.openErr
}
func (c *chatTurn) Begin(context.Context, peer.RelayCorrelation, string) (peer.RelayCall, error) {
	c.w.step("begin")
	if c.w.beginErr != nil {
		return nil, c.w.beginErr
	}
	return &chatCall{c.w}, nil
}

type correlation peer.IntentBinding

func (c correlation) Binding() peer.IntentBinding { return peer.IntentBinding(c) }

type admission struct{ w *world }

func (a *admission) Check(context.Context, peer.IntentBinding) error {
	a.w.step("current")
	if len(a.w.checks) == 0 {
		return nil
	}
	err := a.w.checks[0]
	a.w.checks = a.w.checks[1:]
	return err
}
func (a *admission) Guard() (peer.CurrentTaskAdmission, error) {
	a.w.step("guard")
	return nil, a.w.guardErr
}

type chatCall struct{ w *world }

func (c *chatCall) Return(context.Context) error { c.w.step("return"); return c.w.returnErr }

type route struct {
	w           *world
	participant authority.Participant
}

func (r *route) Read(_ context.Context, in capability.RelayInvocation, path string) (*capability.RelayContent, error) {
	r.w.step("read")
	if r.w.effects.held {
		r.w.t.Error("effects gate held across native work")
	}
	if r.w.content != nil || r.w.readErr != nil {
		return r.w.content, r.w.readErr
	}
	b := in.Binding
	return &capability.RelayContent{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: b.TurnGeneration, CallID: in.CallID, WorkspaceID: in.WorkspaceID, RelativePath: path, Text: "text"}, nil
}
func (r *route) Select(context.Context, capability.RelayInvocation, capability.RelayMutation, capability.RelayMutations) (capability.RelayOperation, error) {
	r.w.step("lease")
	if r.w.selectionErr != nil {
		return nil, r.w.selectionErr
	}
	return &operation{r.w}, nil
}

type mutation struct{ w *world }

func (m mutation) Check(context.Context, capability.RelayInvocation) error {
	m.w.step("check")
	return m.w.mutationErr
}

type operation struct{ w *world }

func (o *operation) Execute(context.Context) (capability.RelayOutcome, error) {
	o.w.step("execute")
	if o.w.executeErr != nil {
		return nil, o.w.executeErr
	}
	return published{o.w.phase, o.w.published}, nil
}
func (o *operation) Read(context.Context) (capability.RelayOutcome, error) {
	o.w.step("observe")
	if o.w.observeErr != nil {
		return nil, o.w.observeErr
	}
	return published{o.w.phase, o.w.published}, nil
}

type published struct{ phase, publication string }

func (p published) Published() (string, string) { return p.phase, p.publication }

type repository struct{ repo.MutationRepository }
type native struct{ store.MutableWorkspace }
type digester struct{ client.MutationDigester }

func TestNewRefusesAMissingPort(t *testing.T) {
	complete := reflect.ValueOf(newWorld(t).deps())
	for i := range complete.NumField() {
		if name := complete.Type().Field(i).Name; name != "Mutations" {
			d := newWorld(t).deps()
			field := reflect.ValueOf(&d).Elem().Field(i)
			field.Set(reflect.Zero(field.Type()))
			if s, err := New(d); s != nil || !errors.Is(err, ErrDependencies) {
				t.Fatal("accepted without", name)
			}
		}
	}
}

func TestWritableNeedsEveryWriteOwner(t *testing.T) {
	for i := range 4 {
		d := newWorld(t).deps()
		switch i {
		case 0:
			d.Mutations.Repository = nil
		case 1:
			d.Mutations.Native = nil
		case 2:
			d.Mutations.Digester = nil
		}
		s, err := New(d)
		if err != nil || s.writable() != (i == 3) {
			t.Fatal("write owners", i, err)
		}
	}
}

func TestReserveTakesOneCallAtATimeOfOneConversation(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	first := &chatTurn{w: w, conversation: "one", binding: w.binding}
	entry, chain, selected, err := s.reserve(first, "handle", "call")
	if err != nil || entry == nil || chain.last != entry || selected != nil {
		t.Fatal("first", err)
	}
	refused := func(turn peer.RelayTurn, handle, call string) {
		t.Helper()
		if _, _, _, err := s.reserve(turn, handle, call); !errors.Is(err, errUnavailable) {
			t.Fatal("reserved", handle, call, err)
		}
	}
	refused(first, "handle", "next")
	entry.settled = true
	refused(first, "handle", "call")
	changed := &chatTurn{w: w, conversation: "one", binding: w.binding}
	changed.binding.TurnID = "other"
	refused(changed, "handle", "next")
	chain.route = &route{w: w}
	next, again, selected, err := s.reserve(first, "handle", "next")
	if err != nil || again != chain || chain.last != next || selected != chain.route {
		t.Fatal("next", err)
	}
	// Another conversation has its own chain; the same handle ID does not join them.
	other := &chatTurn{w: w, conversation: "two", binding: w.binding}
	if _, third, selected, err := s.reserve(other, "handle", "third"); err != nil || third == chain || selected != nil || len(s.turns) != 2 || len(s.calls) != 3 {
		t.Fatal("other conversation", err)
	}
	if !slices.Equal(w.trace, []string(nil)) || w.table.held {
		t.Fatal("reservation had effects", w.trace)
	}
}

func TestIdentifyStopsAtTheFirstRefusal(t *testing.T) {
	for i, want := range [][]string{{"select"}, {"select", "correlate"}} {
		w := newWorld(t)
		refusal := errors.New("refused")
		if i == 0 {
			w.selectErr = refusal
		} else {
			w.correlateErr = refusal
		}
		if _, _, _, err := w.service().identify(context.Background(), "handle"); err != refusal || w.identifiers != 0 || !slices.Equal(w.trace, want) {
			t.Fatal(err, w.trace)
		}
	}
}
