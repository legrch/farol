package intent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

// world is every port of one Service. Each port call is logged, and then runs
// the hook of its name so a test can cancel, withdraw or inspect right there.
type world struct {
	log   []string
	hooks map[string]func()
	fail  map[string]error

	effects     heldGate
	state       heldGate
	unknown     bool
	retiring    bool
	withdrawing bool
	unpublished bool
	active      bool
	fence       uint64
	poisoned    int
	revision    uint64
	ids         int
	now         time.Time
	service     *Service
	// approvals is the clock of later account approvals, opened the one the
	// last account was opened with.
	approvals peerport.IntentClock
	opened    peerport.IntentClock
}

type heldGate struct {
	sync.Mutex
	held bool
}

func (g *heldGate) Lock() {
	g.Mutex.Lock()
	g.held = true
}

func (g *heldGate) Unlock() {
	g.held = false
	g.Mutex.Unlock()
}

func (w *world) at(name string) error {
	w.log = append(w.log, name)
	if hook := w.hooks[name]; hook != nil {
		hook()
	}
	return w.fail[name]
}

func (w *world) approval() authority.Approval {
	return authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/disposable",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
		Capabilities: []authority.Capability{authority.List, authority.Read},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    w.now.Add(time.Hour),
	}
}

var publishedRecord = identity.Publication{
	Fence:         "7",
	StoreRevision: "4",
	Generation:    "3",
}

// Root.
func (w *world) Known() *publication.Known {
	_ = w.at("known")
	if w.unpublished {
		return nil
	}
	return &publication.Known{
		Publication: publishedRecord,
		Approval:    w.approval(),
	}
}

func (w *world) Unknown() bool { return w.unknown }

func (w *world) Withdrawing() bool { return w.withdrawing }

func (w *world) Retiring() bool { return w.retiring }

func (w *world) Inactive(fence uint64) bool {
	_ = w.at("inactive")
	return !w.active && !w.unknown && fence == w.fence
}

func (w *world) Active(fence uint64) bool {
	_ = w.at("active")
	return w.active && !w.unknown && fence == w.fence
}

func (w *world) Admission(params capabilityport.AdmissionParams) peerport.CurrentTaskAdmission {
	fence := params.Fence
	current := params.Current

	return currentFunc(func(ctx context.Context, inspect func(*authority.Binding) error) error {
		if err := w.at("activation"); err != nil {
			return err
		}
		if !w.active || fence != w.fence {
			return errors.New("crossed")
		}
		return current.WithCurrent(ctx, inspect)
	})
}

func (w *world) Commit(params capabilityport.CommitParams) error {
	fence := params.Fence
	activate := params.Activate
	install := params.Install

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

type currentFunc func(context.Context, func(*authority.Binding) error) error

func (f currentFunc) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	return f(ctx, inspect)
}

// Store.
func (w *world) ReadApprovalStatus(context.Context) (repoport.ApprovalStatus, error) {
	err := w.at("status")
	return repoport.ApprovalStatus{
		Revision:        w.revision,
		Generation:      3,
		ApprovalPresent: true,
	}, err
}

func (w *world) AdmitParticipant(_ context.Context, p repoport.AdmitParticipantParams) (*authority.Participant, error) {
	if err := w.at("store-admit"); err != nil {
		return nil, err
	}
	w.revision = p.Revision + 1
	return &authority.Participant{
		Grant: authority.Grant{
			Identity: p.Admission.Identity,
			Policy:   p.Admission.Policy,
		},
		ParticipantID: p.Participant.ParticipantID,
	}, nil
}

// The identity of a root, and that of the Chat host that serves it.
var (
	rootIdentity = authority.PublicationIdentity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		ComputerID:        "computer",
	}
	chatHost = ChatHost{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		Owner:             "owner",
	}
)

// Chat, its captured owner, the account and the promoted turn.
type chatFake struct {
	w    *world
	name string
}

func (c chatFake) Admit(_ context.Context, params peerport.AdmitParams) (peerport.IntentOwner, error) {
	b := params.Binding
	digest := params.Digest

	if err := c.w.at(c.name + "-admit"); err != nil {
		return nil, err
	}
	return &ownerFake{
		w:       c.w,
		binding: b,
		digest:  digest,
	}, nil
}

type ownerFake struct {
	w          *world
	binding    intent.Binding
	digest     string
	promotion  intent.Promotion
	authorize  func(context.Context, peerport.IntentSend) error
	before     func(context.Context) error
	registered *intent.Handle
	// refusedFirst is whether the root was poisoned when live answered false.
	refusedFirst bool
}

func (o *ownerFake) Current() (peerport.CurrentTaskAdmission, error) {
	if err := o.w.at("current"); err != nil {
		return nil, err
	}
	return o.turn(o.binding.TurnID, "chat-admission"), nil
}

func (o *ownerFake) turn(id, name string) currentFunc {
	return func(_ context.Context, inspect func(*authority.Binding) error) error {
		if err := o.w.at(name); err != nil {
			return err
		}
		return inspect(&authority.Binding{
			Identity: authority.Identity{
				OwnerID:   o.binding.OwnerID,
				SessionID: o.binding.SessionID,
				TaskID:    o.binding.TaskID,
				TaskEpoch: o.binding.TaskEpoch,
			},
			ParticipantID: o.binding.ParticipantID,
			TurnID:        id,
		})
	}
}

func (o *ownerFake) Account(now peerport.IntentClock) (peerport.IntentAccount, error) {
	o.w.opened = now
	if err := o.w.at("account-open"); err != nil {
		return nil, err
	}
	return &accountFake{w: o.w}, nil
}

func (o *ownerFake) Promote(_ context.Context, params peerport.PromoteParams) (peerport.IntentTurn, error) {
	in := params.Promotion
	authorize := params.Authorize

	if err := o.w.at("chat-promote"); err != nil {
		return nil, err
	}
	o.promotion, o.authorize = in, authorize
	return o, nil
}

func (o *ownerFake) Retain(_ context.Context, params peerport.RetainParams) (intent.Handle, error) {
	id := params.ID
	before := params.BeforeSend

	err := o.w.at("retain")
	o.before = before
	if o.registered != nil {
		return *o.registered, err
	}
	return intent.Handle{
		ID:      id,
		Binding: o.binding,
	}, err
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

func (o *ownerFake) Withdraw(ctx context.Context) error {
	err := o.w.at("chat-withdraw")
	// A write that the caller's leaving reaches is not confirmed.
	return errors.Join(err, ctx.Err())
}

type accountFake struct {
	w        *world
	approved peerport.IntentObservation
	id       string
}

func (a *accountFake) Approve(_ context.Context, params peerport.ApproveParams) error {
	id := params.ApprovalID
	revision := params.Revision
	seen := params.Seen

	if err := a.w.at("approve-" + strconv.FormatUint(revision, 10)); err != nil {
		return err
	}
	a.id, a.approved = id, seen
	return nil
}

func (a *accountFake) Guard(ctx context.Context, send peerport.IntentSend) (peerport.CurrentTaskAdmission, error) {
	if _, err := send.AccountSnapshot(ctx); err != nil {
		return nil, err
	}
	return currentFunc(func(ctx context.Context, inspect func(*authority.Binding) error) error {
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

func (s sendFake) AccountSnapshot(context.Context) (*peerport.IntentObservation, error) {
	return &peerport.IntentObservation{}, s.w.at("account-facts")
}

// leaseFake is one issued authority over an access repository and admission.
type leaseFake struct {
	w       *world
	current peerport.CurrentTaskAdmission
	binding authority.Binding
}

func (l leaseFake) Binding() authority.Binding { return l.binding }

func (l leaseFake) Deadline() time.Time {
	return l.w.now
}

func (l leaseFake) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	participant := params.ParticipantID
	inspect := params.Inspect

	if err := l.w.at("access"); err != nil {
		return err
	}
	return l.current.WithCurrent(ctx, func(b *authority.Binding) error {
		approval := l.w.approval()
		return inspect(authority.Snapshot{
			Participant: &authority.Participant{ParticipantID: participant},
			Approval:    &approval,
		})
	})
}

type issuerFake struct {
	w       *world
	current peerport.CurrentTaskAdmission
}

func (i issuerFake) Admit(ctx context.Context, kind authority.Capability) (capabilityport.Execution, error) {
	if kind != authority.Read {
		return nil, errors.New("kind")
	}
	if err := i.w.at("issue"); err != nil {
		return nil, err
	}
	// The lease correlates with whatever turn the admission is current for.
	var binding authority.Binding
	if err := i.current.WithCurrent(ctx, func(b *authority.Binding) error { binding = *b; return nil }); err != nil {
		return nil, err
	}
	return leaseFake{
		w:       i.w,
		current: i.current,
		binding: binding,
	}, nil
}

type accessFake struct{}

func (accessFake) WithSnapshot(context.Context, repoport.WithSnapshotParams) error {
	return errors.New("the issuer reads access")
}

type clockFake struct {
	w *world
}

func (c clockFake) Now() time.Time {
	return c.w.now
}

func (c clockFake) NowMillis() uint64 {
	return uint64(c.w.now.UnixMilli())
}

func (w *world) dependencies() Deps {
	claim := func(string) error {
		if w.state.held {
			return errors.New("claim under the state gate")
		}
		return w.at("claim")
	}
	return Deps{
		Effects:        &w.effects,
		State:          &w.state,
		Root:           w,
		Store:          w,
		Claim:          consumeStub(claim),
		ClaimAdmission: admitStub(func(id string) (bool, error) { return true, claim(id) }),
		Identity: publicationIdentityStub(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:         "profile",
				BackendGeneration: "backend",
				OwnerID:           "owner",
				ComputerID:        "computer",
			}
		}),
		Clock:     clockFake{w},
		Approvals: w,
		IDs:       freshIDs(func() (string, error) { w.ids++; return fmt.Sprintf("id-%d", w.ids), w.at("id") }),
		Execution: w,
	}
}

// newWorld is a Service with an attached and shared Chat over an inactive root.
func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{
		hooks:    map[string]func(){},
		fail:     map[string]error{},
		fence:    7,
		revision: 4,
		now:      time.UnixMilli(1900000000000),
	}
	service, err := New(w.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	if err = Attach(service, chatFake{w, "attached"}); err != nil {
		t.Fatal(err)
	}
	if err = Share(service, chatFake{w, "shared"}, chatHost, rootIdentity); err != nil {
		t.Fatal(err)
	}
	w.service = service
	return w
}

func admitCommand(operation string) AdmitIntentCommand {
	return AdmitIntentCommand{
		OperationID:  operation,
		Publication:  publishedRecord,
		SessionID:    "session",
		TaskID:       "task",
		TurnID:       "turn",
		WorkspaceIDs: []string{"work"},
		Digest:       "digest",
	}
}

// admitted is a world with one committed preview and an empty log.
func admitted(t *testing.T) (*world, intent.Receipt) {
	t.Helper()
	w := newWorld(t)
	out, err := w.service.AdmitIntent(context.Background(), admitCommand("admit"))
	if err != nil {
		t.Fatal(err)
	}
	w.log = nil
	return w, out.Receipt
}

func (w *world) owner(t *testing.T) *ownerFake {
	t.Helper()
	p, ok := w.service.captured["admit"]
	if !ok {
		t.Fatal("no captured preview")
	}
	return p.owner.(*ownerFake)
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
	var refused domain.IntentRefusal
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &refused):
		return "refused " + err.Error()
	default:
		return err.Error()
	}
}

// A new owner holds no Chat and no consumed ID, and only Attach and Share give
// it one: nothing else of a root composition can.
func TestNewOwnerHoldsNoChatAndNoConsumedID(t *testing.T) {
	s, err := New((&world{}).dependencies())
	if err != nil {
		t.Fatal(err)
	}
	if s.chat != nil || s.shared != nil || len(s.captured) != 0 || len(s.tasks)+len(s.turns) != 0 {
		t.Fatal("a new owner holds Chat or Task membership")
	}
}

func TestNewRefusesAMissingDependency(t *testing.T) {
	w := &world{}
	strip := []func(*Deps){
		func(d *Deps) { d.Effects = nil }, func(d *Deps) { d.State = nil },
		func(d *Deps) { d.Root = nil }, func(d *Deps) { d.Claim = nil },
		func(d *Deps) { d.ClaimAdmission = nil },
		func(d *Deps) { d.Store = nil }, func(d *Deps) { d.Identity = nil },
		func(d *Deps) { d.Clock = nil }, func(d *Deps) { d.Approvals = nil },
		func(d *Deps) { d.IDs = nil },
		func(d *Deps) { d.Execution = nil },
	}
	for i, drop := range strip {
		d := w.dependencies()
		drop(&d)
		if s, err := New(d); s != nil || !errors.Is(err, errDependencies) {
			t.Fatal(i, s, err)
		}
	}
}

func TestSharedChatIsInstalledOnceBeforeTheFirstPreview(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	if err := Share(w.service, chatFake{w, "second"}, chatHost, rootIdentity); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("shared Chat replaced", err)
	}
	if err := Share(w.service, nil, chatHost, rootIdentity); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("missing Chat shared", err)
	}
	if err := Attach(w.service, nil); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("missing Chat attached", err)
	}
	if _, err := w.service.AdmitIntent(ctx, admitCommand("admit")); err != nil || w.logged("shared-admit") != 1 || w.logged("attached-admit") != 0 {
		t.Fatal("preview admitted outside the shared Chat", err, w.log)
	}
	late, err := New(w.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = late.AdmitIntent(ctx, admitCommand("admit")); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("admitted without Chat", err)
	}
	// An unshared Chat admits, but nothing can look its preview up, and it can
	// no longer be shared.
	w.unknown, w.active = false, false
	w.revision = 4
	if err = Attach(late, chatFake{w, "attached"}); err != nil {
		t.Fatal(err)
	}
	out, err := late.AdmitIntent(ctx, admitCommand("late"))
	if err != nil || w.logged("attached-admit") != 1 {
		t.Fatal(err, w.log)
	}
	if err = late.WithdrawIntent(ctx, WithdrawIntentCommand{
		OperationID: "w",
		Receipt:     out.Receipt,
	}); outcome(err) != "read_intent_unavailable" {
		t.Fatal(err)
	}
	if err = Share(late, chatFake{w, "shared"}, chatHost, rootIdentity); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("Chat shared after a preview", err)
	}
}

func TestSharedChatIsOnlyThatOfItsOwnRoot(t *testing.T) {
	w := newWorld(t)
	service, err := New(w.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	foreign, stranger := chatHost, chatHost
	foreign.BackendGeneration, stranger.Owner = "other", "other"
	for name, host := range map[string]ChatHost{
		"peer":  foreign,
		"owner": stranger,
	} {
		if err := Share(service, chatFake{w, "shared"}, host, rootIdentity); !reflect.DeepEqual(err, workspace.Unavailable()) {
			t.Fatal(name, err)
		}
	}
	// Nothing was installed: the place is still free.
	if err := Share(service, chatFake{w, "shared"}, chatHost, rootIdentity); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewIsSelectedOnlyByItsWholeReceipt(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	changes := map[string]func(*intent.Receipt){
		"owner":       func(r *intent.Receipt) { r.OwnerID = "other" },
		"session":     func(r *intent.Receipt) { r.SessionID = "other" },
		"task":        func(r *intent.Receipt) { r.TaskID = "other" },
		"epoch":       func(r *intent.Receipt) { r.TaskEpoch = "2" },
		"participant": func(r *intent.Receipt) { r.ParticipantID = "other" },
		"turn":        func(r *intent.Receipt) { r.TurnID = "other" },
		"generation":  func(r *intent.Receipt) { r.Generation = "2" },
		"operation":   func(r *intent.Receipt) { r.OperationID = "other" },
		"store":       func(r *intent.Receipt) { r.StoreRevision = "99" },
	}
	for name, change := range changes {
		crossed := receipt
		change(&crossed)
		if err := w.service.WithdrawIntent(ctx, WithdrawIntentCommand{
			OperationID: "w",
			Receipt:     crossed,
		}); outcome(err) != "read_intent_not_owned" {
			t.Fatal(name, err)
		}
	}
	if w.logged("claim") != 0 {
		t.Fatal("unowned receipt claimed")
	}
	w.unknown = true
	if err := w.service.WithdrawIntent(ctx, WithdrawIntentCommand{
		OperationID: "w",
		Receipt:     receipt,
	}); outcome(err) != "read_intent_unavailable" {
		t.Fatal(err)
	}
	if !slices.Equal(w.log, nil) {
		t.Fatal("refused lookup reached a port", w.log)
	}
}

func TestFixtureReadsOneService(t *testing.T) {
	w := newWorld(t)
	if w.service.chat != (chatFake{w, "attached"}) || w.service.shared == nil {
		t.Fatal("Chat owners")
	}
	if _, ok := w.service.captured["admit"]; ok {
		t.Fatal("preview before admission")
	}
	out, err := w.service.AdmitIntent(context.Background(), admitCommand("admit"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.service.lookup(out.Receipt)
	if err != nil || p.account != nil || p.accountReceipt != nil || p.modelCapture != nil {
		t.Fatal(err)
	}
	now := &clockFake{w}
	w.approvals = now
	if _, err = w.service.ApproveIntent(context.Background(), approveCommand(out.Receipt)); err != nil || w.opened != now {
		t.Fatal("approval clock not replaced", err)
	}
}

type freshIDs func() (string, error)

func (f freshIDs) NewID() (string, error) {
	return f()
}

type publicationIdentityStub func() authority.PublicationIdentity

func (f publicationIdentityStub) PublicationIdentity() authority.PublicationIdentity {
	return f()
}

type consumeStub func(id string) error

func (f consumeStub) Consume(id string) error {
	return f(id)
}

type admitStub func(id string) (bool, error)

func (f admitStub) AdmitOperation(id string) (bool, error) {
	return f(id)
}

func (w *world) Issue(p capabilityport.IssueParams) (capabilityport.IntentIssuer, error) {
	return issuerFake{
		w:       w,
		current: p.Current,
	}, w.at("new-issuer")
}
func (w *world) Route(p capabilityport.ComposeParams) (capabilityport.IntentRoute, error) {
	return capabilityport.IntentRoute{
		Access: accessFake{},
		Issuer: issuerFake{
			w:       w,
			current: p.Current,
		},
		Clock:   clockFake{w},
		Install: func() { _ = w.at("install") },
	}, w.at("route")
}
func (w *world) IntentClock() peerport.IntentClock { return w.approvals }
