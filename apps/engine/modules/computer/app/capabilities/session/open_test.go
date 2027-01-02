package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/pkg/fake"
)

// openPorts doubles every Open port. Calls log into the shared calls; a step
// taken while the publication gate is held is logged with a trailing "*".
// Only the Open goroutine reads or writes its fields, except Renew, which
// reports through renewed.
type openPorts struct {
	calls   *calls
	timers  *fake.Timers
	service *Capability[parts]
	held    bool

	settingsErr error
	refreshErr  error
	approvalErr error
	approval    authority.Approval
	// holding is set while WithApproval runs its inspection; withdrawn hands
	// it no approval.
	holding         bool
	withdrawn       bool
	ledger          *ledgerDouble
	reserveErr      error
	unreserved      bool
	checkErr        map[int]error
	checks          int
	identity        clientport.ConnectorIdentity
	composition     clientport.ConnectorComposition
	invalidRoot     bool
	idErrAt         int
	ids             int
	endpoint        *connector.Endpoint
	invalidEndpoint bool
	invalidOpened   bool
	encodeErr       error
	launchErr       error
	ownerErr        error
	routeErr        error
	startErr        error
	closeErr        error // the endpoint's Close
	startNil        bool
	participant     *participantDouble
	launch          capabilityport.ConnectorLaunch
	routeSlot       *Slot[parts]
	startLifetime   context.Context
	encoded         []byte
	snapshotErr     error
	live            *authority.Participant
	renewErr        error
	renewed         chan parts
	// onRenew runs inside Renew, after it reported.
	onRenew func(context.Context)
}

func newOpenPorts(c *calls, now time.Time) *openPorts {
	p := &openPorts{
		calls:    c,
		timers:   &fake.Timers{},
		checkErr: map[int]error{},
		renewed:  make(chan parts, 8),
		identity: clientport.ConnectorIdentity{
			BuildID:           "build",
			ProfileID:         "profile",
			BackendGeneration: "backend",
			OwnerID:           "owner",
			ComputerID:        "computer",
		},
		approval: authority.Approval{
			OwnerID:      "owner",
			ComputerID:   "computer",
			Generation:   3,
			FilePolicy:   authority.RootScopedFiles,
			Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/w", Access: authority.WriteAccess}},
			Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    now.Add(time.Hour),
		},
	}
	p.ledger = &ledgerDouble{
		p:           p,
		disposition: ledger.SettledLedger,
	}
	p.participant = &participantDouble{
		ownerDouble: &ownerDouble{calls: c},
		p:           p,
	}
	return p
}

func (p *openPorts) step(format string, args ...any) {
	if p.held {
		format += "*"
	}
	p.calls.add(format, args...)
}

func (p *openPorts) SettingsCurrent(_ context.Context, publication identity.Publication) error {
	p.step("settings " + publication.Fence)
	return p.settingsErr
}

func (p *openPorts) RefreshApproval(context.Context) error { p.step("refresh"); return p.refreshErr }

func (p *openPorts) WithApproval(_ context.Context, params capabilityport.WithApprovalParams) error {
	publication := params.Publication
	inspect := params.Inspect

	p.step("approval " + publication.Fence)
	if p.approvalErr != nil {
		return p.approvalErr
	}
	p.holding = true
	defer func() { p.holding = false }()
	if p.withdrawn {
		return inspect(nil)
	}
	approval := p.approval.Clone()
	return inspect(&approval)
}

func (p *openPorts) HoldPublication(fn func() error) error {
	p.calls.add("gate")
	p.held = true
	defer func() {
		p.held = false
		p.calls.add("gate free")
	}()
	return fn()
}

func (p *openPorts) HoldWithdrawal(ctx context.Context, run func(context.Context) error) error {
	return p.HoldPublication(func() error { return run(context.WithoutCancel(ctx)) })
}

func (p *openPorts) Identity() clientport.ConnectorIdentity { return p.identity }

func (p *openPorts) Composition() clientport.ConnectorComposition { return p.composition }

func (p *openPorts) Ledger() repoport.ConnectorLedger {
	if p.ledger == nil {
		return nil
	}
	return p.ledger
}

func (p *openPorts) NewID() (string, error) {
	p.ids++
	if p.ids == p.idErrAt {
		return "", errors.New("no entropy")
	}
	return fmt.Sprintf("id-%d", p.ids), nil
}

func (p *openPorts) ValidLifecycleRoot(string) bool { return !p.invalidRoot }

func (p *openPorts) ValidEndpoint(connector.Endpoint) bool { return !p.invalidEndpoint }

func (p *openPorts) ValidOpened(opened connector.Opened) bool { return !p.invalidOpened }

func (p *openPorts) EncodeLaunch(params clientport.EncodeLaunchParams) ([]byte, error) {
	opened := params.Opened
	root := params.LifecycleRoot

	p.step("encode %s %s", opened.Execution.TurnID, root)
	p.encoded = []byte(opened.Endpoint.Token + "\n")
	return p.encoded, p.encodeErr
}

func (p *openPorts) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	p.step("snapshot %s", id)
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.snapshotErr != nil {
		return p.snapshotErr
	}
	return inspect(authority.Snapshot{Participant: p.live})
}

func (p *openPorts) Guard(params capabilityport.GuardParams) *capabilityport.GuardResult[parts] {
	host := params.Host
	publication := params.Publication
	fence := params.Fence

	p.step("guard %s %s %d", host.RuntimeID, publication.Fence, fence)
	return &capabilityport.GuardResult[parts]{
		Attachment: parts{"opened"},
		Revocation: guardDouble{p.calls},
	}
}

func (p *openPorts) Owner(params capabilityport.OwnerParams[parts]) (capabilityport.ConnectorParticipant, error) {
	launch := params.Launch

	p.step("owner %s", launch.Participant.ParticipantID)
	p.launch = launch
	if p.ownerErr != nil {
		return nil, p.ownerErr
	}
	return p.participant, nil
}

func (p *openPorts) Route(params capabilityport.RouteParams[parts, *Slot[parts]]) error {
	a := params.Attachment
	slot := params.Slot
	ceiling := params.Ceiling

	p.step("route %s %s", a.name, ceiling.Participant.ParticipantID)
	p.routeSlot = slot
	return p.routeErr
}

func (p *openPorts) Start(lifetime context.Context, params capabilityport.ConnectorStartParams[parts]) (clientport.ConnectorTransport, error) {
	a := params.Attachment
	binding := params.Binding

	p.step("start %s %s", a.name, binding.RuntimeID)
	p.startLifetime = lifetime
	if p.startNil {
		return nil, p.startErr
	}
	endpoint := connector.Endpoint{
		Binding:    binding,
		SocketPath: "/open.sock",
		Token:      "token",
	}
	if p.endpoint != nil {
		endpoint = *p.endpoint
	}
	return &openTransport{
		p:        p,
		endpoint: endpoint,
	}, p.startErr
}

func (p *openPorts) AttachRenewal(a parts) { p.step("attach renewal %s", a.name) }

func (p *openPorts) Renew(ctx context.Context, a parts) error {
	err := p.renewErr // read before the report: the test changes it after
	p.calls.add("renew %s", a.name)
	p.renewed <- a
	if p.onRenew != nil {
		p.onRenew(ctx)
	}
	return err
}

type openTransport struct {
	p        *openPorts
	endpoint connector.Endpoint
}

func (t *openTransport) Endpoint() connector.Endpoint { return t.endpoint }

func (t *openTransport) Close(context.Context) error {
	t.p.calls.add("transport close")
	return t.p.closeErr
}

func (t *openTransport) Retire() { t.p.calls.add("transport retire") }

func (t *openTransport) PublishLaunch(_ context.Context, data []byte) (*clientport.PublishLaunchResult, error) {
	t.p.step("launch %d", len(data))
	return &clientport.PublishLaunchResult{
		File:   "launch.json",
		Digest: "launch-digest",
	}, t.p.launchErr
}

// participantDouble is the constructed owner. Publish and Resume also log
// whether the slot was installed, startup uncertain, before them.
type participantDouble struct {
	*ownerDouble
	p            *openPorts
	publishErr   error
	resumeErr    error
	ceilingErr   error
	reconnectErr error
	ceiling      *connector.ExecutionCeiling
	onPublish    func() // runs at Publish, before its error
}

func (d *participantDouble) written(name string) {
	d.p.step(name)
	if slot := d.p.service.current; slot == nil || !slot.startupUncertain {
		d.p.calls.add("%s before its slot", name)
	}
}

func (d *participantDouble) Publish(context.Context) error {
	d.written("publish")
	if d.onPublish != nil {
		d.onPublish()
	}
	return d.publishErr
}

func (d *participantDouble) Resume(context.Context) error {
	d.written("resume")
	return d.resumeErr
}

func (d *participantDouble) ExecutionCeiling(context.Context) (*connector.ExecutionCeiling, error) {
	d.p.step("ceiling")
	if d.ceilingErr != nil {
		return nil, d.ceilingErr
	}
	if d.ceiling != nil {
		return d.ceiling, nil
	}
	p := authority.Participant{ParticipantID: d.p.launch.Participant.ParticipantID}
	p.Grant.Policy = d.p.launch.Admission.Policy
	return &connector.ExecutionCeiling{Participant: p}, nil
}

func (d *participantDouble) Reconnect(context.Context) (*authority.Binding, error) {
	d.p.step("reconnect")
	return nil, d.reconnectErr
}

// ledgerDouble is the original mutation ledger. It logs the closed slot it is
// asked about, and a call made under the approval hold.
type ledgerDouble struct {
	p           *openPorts
	disposition ledger.Disposition
	err         error
	// Only the client holding the reservation can check or release it.
	reserved identity.Client
	// onDisposition runs inside each unreserved disposition, before it answers,
	// and onCheck inside each reserved one.
	onDisposition func()
	onCheck       func(check int)
}

func (l *ledgerDouble) called() {
	if l.p.holding {
		l.p.calls.add("ledger under the approval hold")
	}
}

func (l *ledgerDouble) RecoveryDisposition(_ context.Context, arg repoport.RecoveryDispositionParams) (ledger.Disposition, error) {
	l.called()
	closed := l.p.service.closed
	if arg.Reserved {
		l.p.checks++
		l.p.step("check %d %s", l.p.checks, closed.binding.RuntimeID)
		if err := l.p.checkErr[l.p.checks]; err != nil {
			return "", err
		}
		if l.onCheck != nil {
			l.onCheck(l.p.checks)
		}
		if l.reserved == "" || l.reserved != arg.Client {
			return ledger.Unavailable, l.err
		}
		return ledger.SettledLedger, l.err
	}
	l.p.step("disposition %s", closed.attachment.name)
	if l.onDisposition != nil {
		l.onDisposition()
	}
	if l.reserved == arg.Client {
		return ledger.Unavailable, l.err
	}
	return l.disposition, l.err
}

func (l *ledgerDouble) ReserveRecovery(_ context.Context, id identity.Client) (bool, error) {
	l.called()
	l.p.step("reserve %s", l.p.service.closed.binding.RuntimeID)
	if l.p.reserveErr != nil || l.p.unreserved || l.reserved != "" {
		return false, l.p.reserveErr
	}
	l.reserved = id
	return true, nil
}

func (l *ledgerDouble) ReleaseRecovery(id identity.Client) {
	if l.reserved != id {
		return
	}
	l.reserved = ""
	l.p.calls.add("release recovery")
}

func (h *harness) openCommand(operation string) connector.OpenCommand {
	return connector.OpenCommand{
		OperationID: operation,
		Publication: identity.Publication{
			Generation: "3",
			Fence:      "9",
		},
		RuntimeID:           "runtime",
		ConnectorGeneration: "7",
		LaunchDigest:        "launch",
	}
}

// openResult is what one Open answered.
type openResult struct {
	Opened connector.Opened
}

func (h *harness) openWith(cmd connector.OpenCommand) (*openResult, error) {
	opened, err := h.service.Open(context.Background(), cmd)
	if err != nil {
		return nil, err
	}
	return &openResult{Opened: opened}, nil
}

func unknownPublication(err error) bool {
	var first *domain.AuthorityFailure
	return kernel.Of(err) == kernel.Unknown && errors.As(err, &first) && first.Code == "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN"
}

func countOf(log []string, entry string) int {
	n := 0
	for _, e := range log {
		if e == entry {
			n++
		}
	}
	return n
}

func TestOpenWithoutPolicyRefusesBeforeAnyEffect(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps[parts]) {
		d.Policy = nil
	})
	out, err := h.service.Open(t.Context(), h.openCommand("denied"))
	var unpublished *domain.UnpublishedError
	if out != (connector.Opened{}) || !errors.Is(err, errUnavailable) || !errors.As(err, &unpublished) {
		t.Fatal(out, err)
	}
	requireCalls(t, h.calls.take())
	if len(h.service.recentOpens) != 0 || h.service.current != nil {
		t.Fatal("a missing policy spent an attempt or installed a slot")
	}
}

func TestOpenBindsTheHostAndPolicyToTheSession(t *testing.T) {
	original := newHarness(t)
	local := newHarnessWith(t, func(d *Deps[parts]) {
		localSession(d)
		d.Policy = func(approval authority.Approval, _, _ bool) (authority.Policy, authority.Ownership) {
			return connector.LaunchPolicy(approval, false, false)
		}
	})
	for _, h := range []*harness{original, local} {
		h.ports.composition.Write = true
		if _, err := h.openWith(h.openCommand("open")); err != nil {
			t.Fatal(err)
		}
		if h.service.current.Host() != h.ports.launch.Host {
			t.Fatal("the slot and launch disagree")
		}
	}
	first, second := original.ports.launch, local.ports.launch
	want := first.Host
	want.Client = identity.ClaudeLocal
	if first.Host.Client != identity.ChatGPT || second.Host != want || !connector.ValidDigest(first.Host.ConnectionID()) ||
		!connector.ValidDigest(second.Host.ConnectionID()) || first.Host.ConnectionID() == second.Host.ConnectionID() {
		t.Fatal(first.Host, second.Host)
	}
	if first.Participant.MutationOwnership != authority.TaskOwnership || second.Participant.MutationOwnership != authority.NoOwnership ||
		samePolicy(first.Admission.Policy, second.Admission.Policy) {
		t.Fatal("the local session inherited write access")
	}
}

// The exact Open order: claim, Settings join and refresh outside the gate,
// then under it the current approval, guard, owner, the publication after
// the slot is installed, the route, endpoint, launch file and reconnection,
// and the renewal. The opened report, the launch and the slot are exact.
func TestOpenRunsItsStepsInOrder(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = clientport.ConnectorComposition{Write: true}
	cmd := h.openCommand("open")
	root := "/profile/lifecycle"
	cmd.LifecycleRoot = &root
	out, err := h.openWith(cmd)
	if err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "claim open", "settings 9", "refresh", "gate", "approval 9*", "guard runtime 9 9*", "owner id-4*", "publish*",
		"ceiling*", "route opened id-4*", "start opened runtime*", "encode id-5 /profile/lifecycle*", "launch 6*", "reconnect*",
		"attach renewal opened*", "gate free")
	binding := h.binding
	launchFile, launchDigest := "launch.json", "launch-digest"
	want := connector.Opened{
		Endpoint: connector.Endpoint{
			Binding:    binding,
			SocketPath: "/open.sock",
			Token:      "token",
		},
		AdmissionOperationID: "open",
		LaunchFile:           &launchFile,
		LaunchSHA256:         &launchDigest,
		Execution: identity.Execution{
			OwnerID:       "owner",
			SessionID:     "id-1",
			TaskID:        "id-2",
			TaskEpoch:     "1",
			ParticipantID: "id-4",
			TurnID:        "id-5",
			Generation:    "1",
		},
	}
	if out.Opened.Endpoint != want.Endpoint || out.Opened.Execution != want.Execution || out.Opened.AdmissionOperationID != "open" ||
		*out.Opened.LaunchFile != launchFile || *out.Opened.LaunchSHA256 != launchDigest {
		t.Fatalf("opened %+v", out.Opened)
	}
	launch := h.ports.launch
	policy, ownership := connector.LaunchPolicy(h.ports.approval, true, false)
	if launch.Host != (connector.Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		BuildID:             "build",
		RuntimeID:           "runtime",
		ConnectorGeneration: 7,
		LaunchDigest:        "launch",
	}) ||
		launch.TurnCorrelation != "id-5" || launch.Admission.Identity != (authority.Identity{
		OwnerID:   "owner",
		SessionID: "id-1",
		TaskID:    "id-2",
		TaskEpoch: 1,
	}) ||
		launch.Admission.AuthorityID != "id-3" || launch.Admission.ComputerID != "computer" || launch.Admission.ComputerGeneration != 3 ||
		!samePolicy(launch.Admission.Policy, policy) || launch.Participant != (authority.ParticipantAdmission{
		ParticipantID:     "id-4",
		Role:              authority.Main,
		MutationOwnership: ownership,
	}) ||
		ownership != authority.TaskOwnership {
		t.Fatalf("launch %+v", launch)
	}
	slot := h.service.current
	if slot == nil || slot != h.ports.routeSlot || slot.startupUncertain || slot.transport == nil ||
		slot.Host() != launch.Host || slot.Publication() != cmd.Publication || slot.Attachment().name != "opened" || h.ports.startLifetime != h.lifetime {
		t.Fatal("slot", slot)
	}
	if p := slot.participant; p == nil || p.Generation != "7" || p.Publication != cmd.Publication || p.Identity != launch.Participant ||
		p.Admission.AuthorityID != "id-3" || p.Seal.ParticipantID != "id-4" {
		t.Fatal("participant", p)
	}
	if len(h.service.recentOpens) != 1 || !slices.Equal(h.ports.timers.Durations(), []time.Duration{renewalPeriod}) {
		t.Fatal("attempt or renewal", len(h.service.recentOpens), h.ports.timers.Durations())
	}
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	if !h.ports.timers.Stopped(0) {
		t.Fatal("the renewal ticker outlived its Close")
	}
}

func samePolicy(a, b authority.Policy) bool {
	return fmt.Sprintf("%+v", a) == fmt.Sprintf("%+v", b)
}

// Every refusal before the operation claim consumes neither the claim nor the
// attempt window, publishes nothing and builds no guard.
func TestOpenRefusalsBeforeTheClaimConsumeNothing(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*harness, *connector.OpenCommand) context.Context
	}{
		"nil context": {func(*harness, *connector.OpenCommand) context.Context { return nil }},
		"ended context": {func(*harness, *connector.OpenCommand) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
		"ended lifetime": {func(h *harness, _ *connector.OpenCommand) context.Context {
			h.service.cancel()
			return context.Background()
		}},
		"current slot": {func(h *harness, _ *connector.OpenCommand) context.Context {
			h.open("first")
			return context.Background()
		}},
		"attempt window spent": {func(h *harness, _ *connector.OpenCommand) context.Context {
			for range openBurst {
				h.service.recentOpens = append(h.service.recentOpens, h.clock.now)
			}
			return context.Background()
		}},
		"foreign ledger": {func(h *harness, _ *connector.OpenCommand) context.Context {
			h.ports.composition.Foreign = true
			return context.Background()
		}},
		"invalid lifecycle root": {func(h *harness, cmd *connector.OpenCommand) context.Context {
			root := "relative"
			cmd.LifecycleRoot, h.ports.invalidRoot = &root, true
			return context.Background()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			cmd := h.openCommand("refused")
			ctx := test.arrange(h, &cmd)
			h.calls.take()
			before := len(h.service.recentOpens)
			out, err := h.service.Open(ctx, cmd)
			var unpublished *domain.UnpublishedError
			if out != (connector.Opened{}) || !errors.Is(err, errUnavailable) || !errors.As(err, &unpublished) {
				t.Fatal(out, err)
			}
			if log := h.calls.take(); len(log) != 0 || len(h.service.recentOpens) != before {
				t.Fatal("refused before the claim", log, len(h.service.recentOpens))
			}
			if enters, leaves := h.admission.Counts(); enters != leaves {
				t.Fatal("admission kept", enters, leaves)
			}
		})
	}
}

// Every refusal after the claim and before the participant is written is a
// plain refusal that consumed the claim and one attempt and published
// nothing. A guard built before it is closed exactly once. Every one says
// UnpublishedError, and the failure of the publication itself does not.
func TestOpenRefusalsAfterTheClaimPublishNothing(t *testing.T) {
	cause := errors.New("cause")
	for _, test := range []struct {
		name     string
		arrange  func(*harness, *connector.OpenCommand)
		err      error
		log      []string
		attempts int
	}{
		{"claim", func(h *harness, _ *connector.OpenCommand) { h.root.claimErr = cause }, cause, []string{"claim open"}, 0},
		{"settings", func(h *harness, _ *connector.OpenCommand) { h.ports.settingsErr = cause }, cause, []string{"claim open", "settings 9"}, 1},
		{"refresh", func(h *harness, _ *connector.OpenCommand) { h.ports.refreshErr = cause }, cause, []string{"claim open", "settings 9", "refresh"}, 1},
		{"approval", func(h *harness, _ *connector.OpenCommand) { h.ports.approvalErr = cause }, cause,
			[]string{"claim open", "settings 9", "refresh", "gate", "approval 9*", "gate free"}, 1},
		{"generation", func(_ *harness, cmd *connector.OpenCommand) { cmd.ConnectorGeneration = "0" }, errUnavailable,
			[]string{"claim open", "settings 9", "refresh", "gate", "approval 9*", "gate free"}, 1},
		{"id", func(h *harness, _ *connector.OpenCommand) { h.ports.idErrAt = 3 }, nil,
			[]string{"claim open", "settings 9", "refresh", "gate", "approval 9*", "guard runtime 9 9*", "guard close", "gate free"}, 1},
		{"owner", func(h *harness, _ *connector.OpenCommand) { h.ports.ownerErr = cause }, cause,
			[]string{"claim open", "settings 9", "refresh", "gate", "approval 9*", "guard runtime 9 9*", "owner id-4*", "guard close", "gate free"}, 1},
		{"publish", func(h *harness, _ *connector.OpenCommand) { h.ports.participant.publishErr = cause }, cause,
			[]string{"claim open", "settings 9", "refresh", "gate", "approval 9*", "guard runtime 9 9*", "owner id-4*", "publish*", "guard close", "gate free"}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			cmd := h.openCommand("open")
			test.arrange(h, &cmd)
			out, err := h.openWith(cmd)
			if out != nil || err == nil || test.err != nil && !errors.Is(err, test.err) || unknownPublication(err) {
				t.Fatal(out, err)
			}
			var unpublished *domain.UnpublishedError
			if errors.As(err, &unpublished) != (test.name != "publish") {
				t.Fatal("what was published", err)
			}
			requireCalls(t, h.calls.take(), test.log...)
			if len(h.service.recentOpens) != test.attempts || len(h.ports.timers.Durations()) != 0 {
				t.Fatal("attempts or renewal", len(h.service.recentOpens))
			}
			if slot := h.service.current; (slot != nil) != (test.name == "publish") || slot != nil && !slot.startupUncertain {
				t.Fatal("slot", slot)
			}
		})
	}
}

// Every failure after the participant was written is unknown with the
// publication code and its cause, closes the guard exactly once, republishes
// nothing and leaves the slot installed with its startup uncertain for its
// Close.
func TestOpenFailuresAfterPublicationAreUnknown(t *testing.T) {
	cause := errors.New("cause")
	root := "/profile/lifecycle"
	for _, test := range []struct {
		name    string
		arrange func(*harness, *connector.OpenCommand)
		last    string
	}{
		{"ceiling", func(h *harness, _ *connector.OpenCommand) { h.ports.participant.ceilingErr = cause }, "ceiling*"},
		{"route", func(h *harness, _ *connector.OpenCommand) { h.ports.routeErr = cause }, "route opened id-4*"},
		{"start", func(h *harness, _ *connector.OpenCommand) { h.ports.startErr = cause }, "start opened runtime*"},
		{"no endpoint", func(h *harness, _ *connector.OpenCommand) { h.ports.startNil = true }, "start opened runtime*"},
		{"endpoint binding", func(h *harness, _ *connector.OpenCommand) {
			h.ports.endpoint = &connector.Endpoint{Binding: identity.Binding{RuntimeID: "other"}}
		}, "start opened runtime*"},
		{"endpoint shape", func(h *harness, _ *connector.OpenCommand) { h.ports.invalidEndpoint = true }, "start opened runtime*"},
		{"encode", func(h *harness, cmd *connector.OpenCommand) {
			cmd.LifecycleRoot, h.ports.encodeErr = &root, cause
		}, "encode id-5 /profile/lifecycle*"},
		{"launch", func(h *harness, cmd *connector.OpenCommand) {
			cmd.LifecycleRoot, h.ports.launchErr = &root, cause
		}, "launch 6*"},
		{"opened shape", func(h *harness, cmd *connector.OpenCommand) {
			cmd.LifecycleRoot, h.ports.invalidOpened = &root, true
		}, "launch 6*"},
		{"reconnect", func(h *harness, _ *connector.OpenCommand) { h.ports.participant.reconnectErr = cause }, "reconnect*"},
		{"store refusal", func(h *harness, _ *connector.OpenCommand) {
			h.ports.participant.reconnectErr = authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner")
		}, "reconnect*"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			cmd := h.openCommand("open")
			test.arrange(h, &cmd)
			out, err := h.openWith(cmd)
			if out != nil || !unknownPublication(err) {
				t.Fatal(out, err)
			}
			if h.ports.participant.ceilingErr == cause || h.ports.routeErr == cause || h.ports.startErr == cause || h.ports.encodeErr == cause ||
				h.ports.launchErr == cause || h.ports.participant.reconnectErr == cause {
				if !errors.Is(err, cause) {
					t.Fatal("cause lost", err)
				}
			}
			log := h.calls.take()
			at := slices.Index(log, test.last)
			if at < 0 || !slices.Equal(log[at+1:], []string{"guard close", "gate free"}) || countOf(log, "publish*") != 1 || countOf(log, "guard close") != 1 ||
				slices.ContainsFunc(log, func(e string) bool { return strings.HasPrefix(e, "attach renewal") }) {
				t.Fatal("steps", log)
			}
			slot := h.service.current
			if slot == nil || !slot.startupUncertain || slot.participant != nil || len(h.ports.timers.Durations()) != 0 {
				t.Fatal("slot after an unknown Open", slot)
			}
			if (slot.transport != nil) != !slices.Contains([]string{"ceiling", "route", "no endpoint"}, test.name) {
				t.Fatal("transport", slot.transport)
			}
			// Its Close withdraws the participant and still reports the
			// uncertain startup.
			if err := h.service.closeSlot(context.Background(), "", false); !errors.Is(err, errUnavailable) || !slot.Closing() {
				t.Fatal("close of an uncertain slot", err)
			}
			if log := h.calls.take(); countOf(log, "owner withdraw") != 1 || countOf(log, "transport close") != boolInt(slot.transport != nil) {
				t.Fatal("close", log)
			}
		})
	}
}

// A recovery Open consumes the closed origin and retires its owner stop
// presentation before any refusal; a mismatch does not restore it.
func TestOpenRecoveryConsumesTheOriginBeforeAnyRefusal(t *testing.T) {
	mismatches := map[string]func(*harness, *connector.OpenCommand){
		"binding":     func(_ *harness, cmd *connector.OpenCommand) { cmd.RecoveryFrom.BuildID = "other" },
		"publication": func(_ *harness, cmd *connector.OpenCommand) { cmd.Publication.Fence = "8" },
		"profile":     func(h *harness, _ *connector.OpenCommand) { h.ports.identity.ProfileID = "other" },
		"backend":     func(h *harness, _ *connector.OpenCommand) { h.ports.identity.BackendGeneration = "other" },
		"build":       func(h *harness, _ *connector.OpenCommand) { h.ports.identity.BuildID = "other" },
		"owner":       func(h *harness, _ *connector.OpenCommand) { h.ports.identity.OwnerID = "other" },
		"computer":    func(h *harness, _ *connector.OpenCommand) { h.ports.identity.ComputerID = "other" },
		"generation":  func(_ *harness, cmd *connector.OpenCommand) { cmd.ConnectorGeneration = "8" },
		"runtime":     func(_ *harness, cmd *connector.OpenCommand) { cmd.RuntimeID = "runtime" },
		"spent window": func(h *harness, _ *connector.OpenCommand) {
			h.root.claimErr = errors.New("unreachable")
			h.service.recentOpens = slices.Repeat([]time.Time{h.clock.now}, openBurst)
		},
	}
	for name, mismatch := range mismatches {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.closeForRecovery()
			cmd := h.recoveryCommand()
			mismatch(h, &cmd)
			out, err := h.openWith(cmd)
			closed := h.service.closed
			if out != nil || err == nil || closed == nil || !closed.consumed || closed.ownerStopped || !closed.retired {
				t.Fatal(out, err, closed)
			}
			if log := h.calls.take(); len(log) != 0 || len(h.service.recentOpens) != openBurst*boolInt(name == "spent window") {
				t.Fatal("refused recovery", log)
			}
			h.root.claimErr = nil
			h.service.recentOpens = nil
			if _, err = h.openWith(h.recoveryCommand()); !errors.Is(err, errUnavailable) {
				t.Fatal("the consumed origin opened again", err)
			}
		})
	}
	h := newHarness(t)
	if _, err := h.openWith(h.recoveryCommand()); !errors.Is(err, errUnavailable) || len(h.calls.take()) != 0 {
		t.Fatal("recovery without an origin", err)
	}
}

// A refusal at admission entry consumes and retires nothing, and the origin's
// one recovery attempt is still available. A refusal of the request after
// the origin was consumed claims nothing and spends no attempt. A refusal at
// the reservation or at the first ledger recheck comes after the claim and
// the attempt: it consumed and retired the origin, publishes nothing,
// installs no slot and releases the reservation. Moved from the boot test
// TestConnectorRecoveryRefusalsBeforePublicationConsumeExactly.
func TestOpenRecoveryRefusalsConsumeExactly(t *testing.T) {
	root := "/profile/lifecycle"
	for _, test := range []struct {
		name      string
		arrange   func(*harness, *connector.OpenCommand) context.Context
		consumed  bool
		claimed   bool
		attempted bool
		release   bool
	}{
		{
			name: "ended context",
			arrange: func(*harness, *connector.OpenCommand) context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			},
		},
		{
			name: "invalid lifecycle root",
			arrange: func(h *harness, cmd *connector.OpenCommand) context.Context {
				h.ports.invalidRoot = true
				cmd.LifecycleRoot = &root
				return context.Background()
			},
			consumed: true,
		},
		{
			name: "reservation",
			arrange: func(h *harness, _ *connector.OpenCommand) context.Context {
				h.ports.reserveErr = errors.New("unsettled")
				return context.Background()
			},
			consumed:  true,
			claimed:   true,
			attempted: true,
		},
		{
			name: "first ledger recheck",
			arrange: func(h *harness, _ *connector.OpenCommand) context.Context {
				h.ports.checkErr[1] = errors.New("unsettled")
				return context.Background()
			},
			consumed:  true,
			claimed:   true,
			attempted: true,
			release:   true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			h.closeForRecovery()
			cmd := h.recoveryCommand()
			ctx := test.arrange(h, &cmd)
			out, err := h.service.Open(ctx, cmd)
			if out != (connector.Opened{}) || err == nil || unknownPublication(err) {
				t.Fatal(out, err)
			}
			log := h.calls.take()
			closed := h.service.closed
			if closed == nil || closed.consumed != test.consumed || closed.ownerStopped == test.consumed || h.service.current != nil ||
				slices.Contains(log, "claim recover") != test.claimed || len(h.service.recentOpens) != boolInt(test.attempted) ||
				countOf(log, "publish*") != 0 || slices.Contains(log, "release recovery") != test.release {
				t.Fatal("consumed, retired, claimed or attempted the wrong things", closed, len(h.service.recentOpens), log)
			}
			h.ports.invalidRoot, h.ports.reserveErr, h.ports.checkErr[1] = false, nil, nil
			_, err = h.openWith(h.recoveryCommand())
			if test.consumed != (err != nil) {
				t.Fatal("the origin's one recovery attempt was not kept exactly", err)
			}
		})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A recovery Open reserves the ledger under the gate, rechecks it before the
// publication and at each later step, and releases it inside the gate on
// every return.
func TestOpenRecoveryRechecksTheLedgerAndReleasesIt(t *testing.T) {
	h := newHarness(t)
	h.closeForRecovery()
	root := "/profile/lifecycle"
	cmd := h.recoveryCommand()
	cmd.LifecycleRoot = &root
	if _, err := h.openWith(cmd); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "claim recover", "settings 1", "refresh", "gate", "approval 1*", "approval 1*", "reserve runtime*", "guard recovered 1 1*",
		"owner id-4*", "approval 1*", "check 1 runtime*", "publish*", "ceiling*", "route opened id-4*", "approval 1*", "check 2 runtime*", "start opened recovered*",
		"approval 1*", "check 3 runtime*", "encode id-5 /profile/lifecycle*", "launch 6*", "reconnect*", "approval 1*", "check 4 runtime*",
		"attach renewal opened*", "release recovery", "gate free")
	if closed := h.service.closed; closed == nil || !closed.consumed {
		t.Fatal("a recovery Open forgot its origin", closed)
	}
	for check, plain := range map[int]bool{
		1: true,
		2: false,
		3: false,
		4: false,
	} {
		t.Run(fmt.Sprint("check ", check), func(t *testing.T) {
			h := newHarness(t)
			h.closeForRecovery()
			cmd := h.recoveryCommand()
			cmd.LifecycleRoot = &root
			cause := errors.New("unsettled")
			h.ports.checkErr[check] = cause
			_, err := h.openWith(cmd)
			if !errors.Is(err, errUnavailable) || unknownPublication(err) == plain {
				t.Fatal(err)
			}
			log := h.calls.take()
			if countOf(log, "guard close") != 1 || !slices.Equal(log[len(log)-3:], []string{"guard close", "release recovery", "gate free"}) ||
				countOf(log, "publish*") != boolInt(!plain) {
				t.Fatal(log)
			}
		})
	}
	h = newHarness(t)
	h.closeForRecovery()
	h.ports.reserveErr = errors.New("unsettled")
	if _, err := h.openWith(h.recoveryCommand()); !errors.Is(err, errUnavailable) || unknownPublication(err) {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "claim recover", "settings 1", "refresh", "gate", "approval 1*", "approval 1*", "reserve runtime*", "gate free")
}

// The final ledger wait ignores cancellation: a Shutdown or a lost request that
// overtakes it leaves an unknown startup, never an opened slot.
func TestOpenRecoveryEndedDuringTheFinalLedgerWaitNeverSucceeds(t *testing.T) {
	for _, ended := range []string{"lifetime", "request"} {
		h := newHarness(t)
		h.closeForRecovery()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.ports.ledger.onCheck = func(check int) {
			// Without a launch file the third check is the last.
			if check == 3 && ended == "lifetime" {
				h.service.cancel()
			} else if check == 3 {
				cancel()
			}
		}
		out, err := h.service.Open(ctx, h.recoveryCommand())
		log := h.calls.take()
		if out != (connector.Opened{}) || !errors.Is(err, context.Canceled) || !unknownPublication(err) || countOf(log, "release recovery") != 1 || countOf(log, "attach renewal opened*") != 0 {
			t.Fatal(ended, out, err, log)
		}
		if slot := h.service.current; slot == nil || !slot.startupUncertain {
			t.Fatal(ended, "the interrupted startup was forgotten", slot)
		}
	}
}

// A manual Open retires the closed origin only once its owner is constructed
// and before the publication; an earlier refusal keeps it.
func TestOpenManualForgetsTheClosedOriginBeforePublication(t *testing.T) {
	h := newHarness(t)
	h.closeForRecovery()
	h.ports.ownerErr = errors.New("constructor")
	if _, err := h.openWith(h.openCommand("refused")); err == nil {
		t.Fatal("owner failure opened")
	}
	if closed := h.service.closed; closed == nil || closed.consumed || closed.ownerStopped || !closed.retired {
		t.Fatal("a refused manual Open changed the origin beyond its presentation", closed)
	}
	h.ports.ownerErr = nil
	h.ports.participant.publishErr = errors.New("lost")
	kept := true
	h.ports.participant.onPublish = func() { kept = h.service.closed != nil }
	if _, err := h.openWith(h.openCommand("manual")); err == nil {
		t.Fatal("publish failure opened")
	}
	if kept || h.service.closed != nil {
		t.Fatal("the publication kept the old recovery opportunity")
	}
}

// Without a lifecycle root nothing is encoded or launched, and without write
// composition the policy is read-only.
func TestOpenWithoutALifecycleRootPublishesNoLaunch(t *testing.T) {
	h := newHarness(t)
	out, err := h.openWith(h.openCommand("open"))
	if err != nil || out.Opened.LaunchFile != nil || out.Opened.LaunchSHA256 != nil {
		t.Fatal(out, err)
	}
	requireCalls(t, h.calls.take(), "claim open", "settings 9", "refresh", "gate", "approval 9*", "guard runtime 9 9*", "owner id-4*", "publish*",
		"ceiling*", "route opened id-4*", "start opened runtime*", "reconnect*", "attach renewal opened*", "gate free")
	if h.ports.launch.Participant.MutationOwnership != authority.NoOwnership {
		t.Fatal("read-only launch", h.ports.launch)
	}
}

func TestOpenReportsOnlyWithheldWorkspaceCommands(t *testing.T) {
	for _, tc := range []struct {
		on       bool
		selected bool
		want     string
	}{{false, false, ""}, {true, true, ""}, {true, false, "executable_integrity"}} {
		h := newHarness(t)
		h.ports.composition = clientport.ConnectorComposition{
			Write:        true,
			Shell:        tc.selected,
			ShellRefusal: "executable_integrity",
		}
		if tc.on {
			h.ports.approval.Commands = authority.WorkspaceCommands
			h.ports.approval.Capabilities = append(h.ports.approval.Capabilities, authority.Shell)
		}
		out, err := h.openWith(h.openCommand("open"))
		if err != nil {
			t.Fatal(err)
		}
		if out.Opened.Commands != h.ports.launch.Admission.Policy.Commands {
			t.Fatal("wrong effective commands")
		}
		reason := out.Opened.ShellRefusal
		if (reason == nil) != (tc.want == "") || reason != nil && *reason != tc.want {
			t.Fatalf("on %t selected %t: %v", tc.on, tc.selected, reason)
		}
		if !tc.selected && (h.ports.launch.Admission.Policy.Commands != authority.NoCommands || slices.Contains(h.ports.launch.Admission.Policy.Capabilities, authority.Shell)) {
			t.Fatal("diagnostic granted a command")
		}
	}
}

func TestOpenFullWithoutFoldersOrRestrictedSelection(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = clientport.ConnectorComposition{
		Write:        true,
		ShellRefusal: "executable_integrity",
	}
	a := &h.ports.approval
	a.Workspaces = nil
	a.Commands, a.Network, a.Capabilities = authority.FullCommands, authority.ApprovedNetwork, []authority.Capability{authority.Shell}
	out, err := h.openWith(h.openCommand("open"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Opened.Commands != authority.FullCommands || out.Opened.ShellRefusal != nil || !h.ports.launch.Admission.Policy.WithoutFolders() || h.ports.launch.Participant.MutationOwnership != authority.TaskOwnership {
		t.Fatal("full shell depends on restricted support")
	}
}
