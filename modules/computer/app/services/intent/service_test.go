package intent_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/intent"
)

// world is every port of one Service. Each port call is logged, and then runs
// the hook of its name so a test can cancel, withdraw or inspect right there.
type world struct {
	log   []string
	hooks map[string]func()
	fail  map[string]error

	effects, state    heldGate
	unknown, retiring bool
	withdrawing       bool
	unpublished       bool
	active            bool
	fence             uint64
	poisoned          int
	revision          uint64
	ids               int
	now               time.Time
	service           *intentsvc.Service
}

type heldGate struct {
	sync.Mutex
	held bool
}

func (g *heldGate) Lock()   { g.Mutex.Lock(); g.held = true }
func (g *heldGate) Unlock() { g.held = false; g.Mutex.Unlock() }

func (w *world) at(name string) error {
	w.log = append(w.log, name)
	if hook := w.hooks[name]; hook != nil {
		hook()
	}
	return w.fail[name]
}

func (w *world) approval() authority.Approval {
	return authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: w.now.Add(time.Hour)}
}

var publication = connector.Publication{Fence: "7", StoreRevision: "4", Generation: "3"}

// Root.
func (w *world) Known() (connector.Publication, authority.Approval, bool) {
	_ = w.at("known")
	return publication, w.approval(), !w.unpublished
}
func (w *world) Unknown() bool     { return w.unknown }
func (w *world) Withdrawing() bool { return w.withdrawing }
func (w *world) Retiring() bool    { return w.retiring }
func (w *world) Inactive(fence uint64) bool {
	_ = w.at("inactive")
	return !w.active && !w.unknown && fence == w.fence
}
func (w *world) Active(fence uint64) bool {
	_ = w.at("active")
	return w.active && !w.unknown && fence == w.fence
}
func (w *world) Admission(fence uint64, current peer.CurrentTaskAdmission) peer.CurrentTaskAdmission {
	return currentFunc(func(ctx context.Context, inspect func(*peer.TaskBinding) error) error {
		if err := w.at("activation"); err != nil {
			return err
		}
		if !w.active || fence != w.fence {
			return errors.New("crossed")
		}
		return current.WithCurrent(ctx, inspect)
	})
}
func (w *world) Commit(fence uint64, activate bool, install func()) error {
	if err := w.at("commit"); err != nil {
		return err
	}
	if w.unknown || fence != w.fence {
		w.unknown = true
		return errors.New("crossed")
	}
	install()
	w.active = activate
	return nil
}
func (w *world) Poison() {
	_ = w.at("poison")
	w.poisoned++
	w.unknown, w.active = true, false
}

type currentFunc func(context.Context, func(*peer.TaskBinding) error) error

func (f currentFunc) WithCurrent(ctx context.Context, inspect func(*peer.TaskBinding) error) error {
	return f(ctx, inspect)
}

// Store.
func (w *world) Status(context.Context) (repo.ApprovalStatus, error) {
	err := w.at("status")
	return repo.ApprovalStatus{Revision: w.revision, Generation: 3, ApprovalPresent: true}, err
}
func (w *world) Admit(_ context.Context, revision uint64, a authority.Admission, p authority.ParticipantAdmission) (*authority.Participant, error) {
	if err := w.at("store-admit"); err != nil {
		return nil, err
	}
	w.revision = revision + 1
	return &authority.Participant{Grant: authority.Grant{Identity: a.Identity, Policy: a.Policy}, ParticipantID: p.ParticipantID}, nil
}

// Chat, its captured owner, the account and the promoted turn.
type chatFake struct {
	w    *world
	name string
}

func (c chatFake) Admit(_ context.Context, b peer.IntentBinding, digest string) (peer.IntentOwner, error) {
	if err := c.w.at(c.name + "-admit"); err != nil {
		return nil, err
	}
	return &ownerFake{w: c.w, binding: b, digest: digest}, nil
}

type ownerFake struct {
	w         *world
	binding   peer.IntentBinding
	digest    string
	promotion peer.IntentPromotion
	authorize func(context.Context, peer.IntentSend) error
	before    func(context.Context) error
	// refusedFirst is whether the root was poisoned when live answered false.
	refusedFirst bool
}

func (o *ownerFake) Current() (peer.CurrentTaskAdmission, error) {
	if err := o.w.at("current"); err != nil {
		return nil, err
	}
	return o.turn(o.binding.TurnID, "chat-admission"), nil
}
func (o *ownerFake) turn(id, name string) currentFunc {
	return func(_ context.Context, inspect func(*peer.TaskBinding) error) error {
		if err := o.w.at(name); err != nil {
			return err
		}
		return inspect(&peer.TaskBinding{Identity: authority.Identity{OwnerID: o.binding.OwnerID, SessionID: o.binding.SessionID, TaskID: o.binding.TaskID, TaskEpoch: o.binding.TaskEpoch}, ParticipantID: o.binding.ParticipantID, TurnID: id})
	}
}
func (o *ownerFake) Account(peer.IntentClock) (peer.IntentAccount, error) {
	if err := o.w.at("account-open"); err != nil {
		return nil, err
	}
	return &accountFake{w: o.w}, nil
}
func (o *ownerFake) Promote(_ context.Context, in peer.IntentPromotion, authorize func(context.Context, peer.IntentSend) error) (peer.IntentTurn, error) {
	if err := o.w.at("chat-promote"); err != nil {
		return nil, err
	}
	o.promotion, o.authorize = in, authorize
	return o, nil
}
func (o *ownerFake) Retain(id string, before func(context.Context) error) peer.IntentHandle {
	_ = o.w.at("retain")
	o.before = before
	return peer.IntentHandle{ID: id, Binding: o.binding}
}

// Confirm stands for Chat's held writer: chat-confirm is its queueing write,
// then the answer of live publishes the turn or cancels it.
func (o *ownerFake) Confirm(_ context.Context, live func() bool) error {
	if err := o.w.at("chat-confirm"); err != nil {
		return err
	}
	if live() {
		return o.w.at("chat-publish")
	}
	o.refusedFirst = o.w.unknown
	return o.w.at("chat-cancel")
}
func (o *ownerFake) Withdraw(context.Context) error { return o.w.at("chat-withdraw") }

type accountFake struct {
	w        *world
	approved peer.IntentObservation
	id       string
}

func (a *accountFake) Approve(_ context.Context, id string, revision uint64, seen peer.IntentObservation) error {
	if err := a.w.at("approve-" + strconv.FormatUint(revision, 10)); err != nil {
		return err
	}
	a.id, a.approved = id, seen
	return nil
}
func (a *accountFake) Revoke(_ context.Context, revision uint64) (uint64, error) {
	err := a.w.at("revoke-" + strconv.FormatUint(revision, 10))
	return revision + 1, err
}
func (a *accountFake) Guard(ctx context.Context, send peer.IntentSend) (peer.CurrentTaskAdmission, error) {
	if _, err := send.AccountSnapshot(ctx); err != nil {
		return nil, err
	}
	return currentFunc(func(ctx context.Context, inspect func(*peer.TaskBinding) error) error {
		if err := a.w.at("grant"); err != nil {
			return err
		}
		return send.WithCurrent(ctx, inspect)
	}), nil
}

// sendFake is one live dispatch capability of a turn.
type sendFake struct {
	currentFunc
	w *world
}

func (s sendFake) AccountSnapshot(context.Context) (*peer.IntentObservation, error) {
	return &peer.IntentObservation{}, s.w.at("account-facts")
}

// leaseFake is one issued authority over an access repository and admission.
type leaseFake struct {
	w       *world
	current peer.CurrentTaskAdmission
	binding peer.TaskBinding
}

func (l leaseFake) Binding() peer.TaskBinding { return l.binding }
func (l leaseFake) WithSnapshot(ctx context.Context, participant string, inspect func(port.AccessSnapshot) error) error {
	if err := l.w.at("access"); err != nil {
		return err
	}
	return l.current.WithCurrent(ctx, func(b *peer.TaskBinding) error {
		approval := l.w.approval()
		return inspect(port.AccessSnapshot{Participant: &authority.Participant{ParticipantID: participant}, Approval: &approval})
	})
}

type issuerFake struct {
	w       *world
	current peer.CurrentTaskAdmission
}

func (i issuerFake) Admit(ctx context.Context, kind authority.Capability) (capability.ExecutionAccessRepository, error) {
	if kind != authority.Read {
		return nil, errors.New("kind")
	}
	if err := i.w.at("issue"); err != nil {
		return nil, err
	}
	// The lease correlates with whatever turn the admission is current for.
	var binding peer.TaskBinding
	if err := i.current.WithCurrent(ctx, func(b *peer.TaskBinding) error { binding = *b; return nil }); err != nil {
		return nil, err
	}
	return leaseFake{w: i.w, current: i.current, binding: binding}, nil
}

type accessFake struct{}

func (accessFake) WithSnapshot(context.Context, string, func(port.AccessSnapshot) error) error {
	return errors.New("the issuer reads access")
}

type clockFake struct{ w *world }

func (c clockFake) Now() time.Time    { return c.w.now }
func (c clockFake) NowMillis() uint64 { return uint64(c.w.now.UnixMilli()) }

func (w *world) dependencies() intentsvc.Dependencies {
	return intentsvc.Dependencies{
		Effects: &w.effects, State: &w.state, Root: w, Store: w,
		Claim: func(operation string) error {
			if w.state.held {
				return errors.New("claim under the state gate")
			}
			return w.at("claim")
		},
		Identity: func() repo.PublicationIdentity {
			return repo.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
		},
		Clock: clockFake{w}, Approvals: clockFake{w},
		NewID:       func() (string, error) { w.ids++; return fmt.Sprintf("id-%d", w.ids), w.at("id") },
		ValidID:     func(id string) bool { return id != "" },
		Unavailable: func() error { return errUnavailable },
		Issue: func(_ repo.AccessRepository, current peer.CurrentTaskAdmission, _ port.Clock, _ authority.Participant, _ authority.Approval) (capability.IntentIssuer, error) {
			return issuerFake{w: w, current: current}, w.at("new-issuer")
		},
		Route: func(current peer.CurrentTaskAdmission, _ authority.Participant, _ authority.Approval) (capability.IntentRoute, error) {
			return capability.IntentRoute{Access: accessFake{}, Issuer: issuerFake{w: w, current: current}, Clock: clockFake{w}, Install: func() { _ = w.at("install") }}, w.at("route")
		},
	}
}

var errUnavailable = errors.New("unavailable")

// newWorld is a Service with an attached and shared Chat over an inactive root.
func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{hooks: map[string]func(){}, fail: map[string]error{}, fence: 7, revision: 4, now: time.UnixMilli(1900000000000)}
	service, err := intentsvc.New(w.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = service.Attach(ctx, intentsvc.AttachCommand{Chat: chatFake{w, "attached"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Share(ctx, intentsvc.ShareCommand{Chat: chatFake{w, "shared"}}); err != nil {
		t.Fatal(err)
	}
	w.service = service
	return w
}

func admitCommand(operation string) intentsvc.AdmitCommand {
	return intentsvc.AdmitCommand{OperationID: operation, Publication: publication, SessionID: "session", TaskID: "task", TurnID: "turn", WorkspaceIDs: []string{"work"}, Digest: "digest"}
}

// admitted is a world with one committed preview and an empty log.
func admitted(t *testing.T) (*world, peer.IntentReceipt) {
	t.Helper()
	w := newWorld(t)
	out, err := w.service.Admit(context.Background(), admitCommand("admit"))
	if err != nil {
		t.Fatal(err)
	}
	w.log = nil
	return w, out.Receipt
}

func (w *world) owner(t *testing.T) *ownerFake {
	t.Helper()
	p, ok := intentsvc.FixtureOf(w.service).Lookup("admit")
	if !ok {
		t.Fatal("no captured preview")
	}
	return p.Owner().(*ownerFake)
}

func (w *world) logged(name string) int {
	n := 0
	for _, v := range w.log {
		if v == name {
			n++
		}
	}
	return n
}

func (w *world) order(t *testing.T, names ...string) {
	t.Helper()
	at := 0
	for _, v := range w.log {
		if at < len(names) && v == names[at] {
			at++
		}
	}
	if at != len(names) {
		t.Fatal("order", names[at:], "missing from", w.log)
	}
}

// outcome is the error text, marking a known refusal.
func outcome(err error) string {
	var refusal intent.Refusal
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &refusal):
		return "refused " + err.Error()
	default:
		return err.Error()
	}
}

func TestNewRefusesAMissingDependency(t *testing.T) {
	w := &world{}
	strip := []func(*intentsvc.Dependencies){
		func(d *intentsvc.Dependencies) { d.Effects = nil }, func(d *intentsvc.Dependencies) { d.State = nil },
		func(d *intentsvc.Dependencies) { d.Root = nil }, func(d *intentsvc.Dependencies) { d.Claim = nil },
		func(d *intentsvc.Dependencies) { d.Store = nil }, func(d *intentsvc.Dependencies) { d.Identity = nil },
		func(d *intentsvc.Dependencies) { d.Clock = nil }, func(d *intentsvc.Dependencies) { d.Approvals = nil },
		func(d *intentsvc.Dependencies) { d.NewID = nil }, func(d *intentsvc.Dependencies) { d.ValidID = nil },
		func(d *intentsvc.Dependencies) { d.Unavailable = nil }, func(d *intentsvc.Dependencies) { d.Issue = nil },
		func(d *intentsvc.Dependencies) { d.Route = nil },
	}
	for i, drop := range strip {
		d := w.dependencies()
		drop(&d)
		if s, err := intentsvc.New(d); s != nil || !errors.Is(err, intentsvc.ErrDependencies) {
			t.Fatal(i, s, err)
		}
	}
}

func TestSharedChatIsInstalledOnceBeforeTheFirstPreview(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	if _, err := w.service.Share(ctx, intentsvc.ShareCommand{Chat: chatFake{w, "second"}}); !errors.Is(err, errUnavailable) {
		t.Fatal("shared Chat replaced", err)
	}
	if _, err := w.service.Share(ctx, intentsvc.ShareCommand{}); !errors.Is(err, errUnavailable) {
		t.Fatal("missing Chat shared", err)
	}
	if _, err := w.service.Attach(ctx, intentsvc.AttachCommand{}); !errors.Is(err, errUnavailable) {
		t.Fatal("missing Chat attached", err)
	}
	if _, err := w.service.Admit(ctx, admitCommand("admit")); err != nil || w.logged("shared-admit") != 1 || w.logged("attached-admit") != 0 {
		t.Fatal("preview admitted outside the shared Chat", err, w.log)
	}
	late, err := intentsvc.New(w.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = late.Admit(ctx, admitCommand("admit")); !errors.Is(err, errUnavailable) {
		t.Fatal("admitted without Chat", err)
	}
	// An unshared Chat admits, but nothing can look its preview up, and it can
	// no longer be shared.
	w.unknown, w.active = false, false
	w.revision = 4
	if _, err = late.Attach(ctx, intentsvc.AttachCommand{Chat: chatFake{w, "attached"}}); err != nil {
		t.Fatal(err)
	}
	out, err := late.Admit(ctx, admitCommand("late"))
	if err != nil || w.logged("attached-admit") != 1 {
		t.Fatal(err, w.log)
	}
	if _, err = late.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: "w", Receipt: out.Receipt}); outcome(err) != "read_intent_unavailable" {
		t.Fatal(err)
	}
	if _, err = late.Share(ctx, intentsvc.ShareCommand{Chat: chatFake{w, "shared"}}); !errors.Is(err, errUnavailable) {
		t.Fatal("Chat shared after a preview", err)
	}
}

func TestPreviewIsSelectedOnlyByItsWholeReceipt(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	changes := map[string]func(*peer.IntentReceipt){
		"owner": func(r *peer.IntentReceipt) { r.OwnerID = "other" }, "session": func(r *peer.IntentReceipt) { r.SessionID = "other" },
		"task": func(r *peer.IntentReceipt) { r.TaskID = "other" }, "epoch": func(r *peer.IntentReceipt) { r.TaskEpoch = "2" },
		"participant": func(r *peer.IntentReceipt) { r.ParticipantID = "other" }, "turn": func(r *peer.IntentReceipt) { r.TurnID = "other" },
		"generation": func(r *peer.IntentReceipt) { r.Generation = "2" }, "operation": func(r *peer.IntentReceipt) { r.OperationID = "other" },
		"store": func(r *peer.IntentReceipt) { r.StoreRevision = "99" },
	}
	for name, change := range changes {
		crossed := receipt
		change(&crossed)
		if _, err := w.service.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: "w", Receipt: crossed}); outcome(err) != "read_intent_not_owned" {
			t.Fatal(name, err)
		}
	}
	if w.logged("claim") != 0 {
		t.Fatal("unowned receipt claimed")
	}
	w.unknown = true
	if _, err := w.service.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: "w", Receipt: receipt}); outcome(err) != "read_intent_unavailable" {
		t.Fatal(err)
	}
	if !slices.Equal(w.log, nil) {
		t.Fatal("refused lookup reached a port", w.log)
	}
}
