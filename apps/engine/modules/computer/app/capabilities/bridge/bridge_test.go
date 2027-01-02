package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// starting is every port of one real session owner, so that the slot is the
// only state of these tests. log keeps what was done, in order.
type starting struct {
	clientport.ConnectorObserver[struct{}]
	log            []string
	ownerErr       error
	publishErr     error
	closeErr       error
	publicationErr error
	settingsErr    error
	refreshErr     error
	// live: the journal still reads a participant. unreadable: it reads nothing.
	// withdrawErr: it takes no revocation.
	live        bool
	unreadable  error
	withdrawErr error
	// handler, where set, is a request the endpoint still serves: a close waits
	// for it until it ends.
	handler chan struct{}
	now     time.Time
}

// Now is a clock the test moves.
func (p *starting) Now() time.Time { return p.now }

func (p *starting) did(name string) {
	p.log = append(p.log, name)
}

func (p *starting) count(name string) (n int) {
	for _, entry := range p.log {
		if entry == name {
			n++
		}
	}
	return n
}

// WithSnapshot reads no live participant: the next open admits a new one.
func (p *starting) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	if p.unreadable != nil {
		return p.unreadable
	}
	out := authority.Snapshot{}
	if p.live {
		out.Participant = &authority.Participant{}
	}
	return inspect(out)
}

func (p *starting) Claim(string) error { return nil }

func (p *starting) DetachRenewal(struct{}) {}

func (p *starting) WithdrawConnector(context.Context, string) error {
	p.did("revoked")
	if p.withdrawErr == nil {
		p.live = false
	}
	return p.withdrawErr
}

func (p *starting) StopRestricted(context.Context) (bool, error) {
	return false, nil
}

func (p *starting) SettingsCurrent(context.Context, identity.Publication) error {
	return p.settingsErr
}

func (p *starting) RefreshApproval(context.Context) error { return p.refreshErr }

func (p *starting) WithApproval(_ context.Context, params capabilityport.WithApprovalParams) error {
	inspect := params.Inspect

	return inspect(&authority.Approval{
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   3,
		FilePolicy:   authority.RootScopedFiles,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/w", Access: authority.WriteAccess}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    time.Unix(1900000000, 0).Add(time.Hour),
	})
}

func (p *starting) HoldPublication(fn func() error) error {
	return fn()
}

func (p *starting) HoldWithdrawal(ctx context.Context, fn func(context.Context) error) error {
	return fn(context.WithoutCancel(ctx))
}

func (p *starting) Identity() clientport.ConnectorIdentity {
	return clientport.ConnectorIdentity{
		BuildID:           "build",
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		ComputerID:        "computer",
	}
}

func (p *starting) Composition() clientport.ConnectorComposition {
	return clientport.ConnectorComposition{}
}

func (p *starting) Ledger() repoport.ConnectorLedger {
	return settledLedger{}
}

func (p *starting) NewID() (string, error) {
	return "participant", nil
}

func (p *starting) ValidLifecycleRoot(string) bool { return true }

func (p *starting) ValidEndpoint(connector.Endpoint) bool { return true }

func (p *starting) ValidOpened(connector.Opened) bool { return true }

func (p *starting) EncodeLaunch(clientport.EncodeLaunchParams) ([]byte, error) {
	return []byte("launch"), nil
}

func (p *starting) Guard(capabilityport.GuardParams) *capabilityport.GuardResult[struct{}] {
	return &capabilityport.GuardResult[struct{}]{
		Attachment: struct{}{},
		Revocation: p,
	}
}

func (p *starting) Owner(capabilityport.OwnerParams[struct{}]) (capabilityport.ConnectorParticipant, error) {
	return p, p.ownerErr
}

func (p *starting) Route(capabilityport.RouteParams[struct{}, *sessioncap.Slot[struct{}]]) error {
	return nil
}

func (p *starting) Start(_ context.Context, params capabilityport.ConnectorStartParams[struct{}]) (clientport.ConnectorTransport, error) {
	binding := params.Binding

	return &startingTransport{
		p:       p,
		binding: binding,
	}, nil
}

func (p *starting) AttachRenewal(struct{}) {}

func (p *starting) Renew(context.Context, struct{}) error { return nil }

func (p *starting) Publish(context.Context) error {
	p.did("publish")
	return p.publishErr
}

func (p *starting) Resume(context.Context) error {
	p.did("publish")
	return p.publishErr
}

func (p *starting) Reconnect(context.Context) (*authority.Binding, error) {
	return nil, nil
}

func (p *starting) ExecutionCeiling(context.Context) (*connector.ExecutionCeiling, error) {
	return &connector.ExecutionCeiling{}, nil
}

func (p *starting) Withdraw(ctx context.Context) error {
	return ctx.Err()
}

func (p *starting) WithdrawOriginalStop(context.Context, string) error { return nil }

func (p *starting) ValidateOriginalStopConnector(context.Context, repoport.ValidateOriginalStopConnectorParams) error {
	return nil
}

func (p *starting) Release(context.Context) error { return nil }

func (p *starting) ConfirmOwnerStop(context.Context) error { return nil }

// Close is the slot guard's.
func (p *starting) Close() {}

type settledLedger struct{}

func (settledLedger) RecoveryDisposition(context.Context, repoport.RecoveryDispositionParams) (ledger.Disposition, error) {
	return ledger.SettledLedger, nil
}

func (settledLedger) ReserveRecovery(context.Context, identity.Client) (bool, error) {
	return true, nil
}

func (settledLedger) ReleaseRecovery(identity.Client) {}

type startingTransport struct {
	p       *starting
	binding identity.Binding
	// asked: the one close was asked, and every later call observes it.
	asked bool
}

func (t *startingTransport) Endpoint() connector.Endpoint {
	return connector.Endpoint{
		Binding:    t.binding,
		SocketPath: "/open.sock",
		Token:      strings.Repeat("A", 43),
	}
}

func (t *startingTransport) Close(ctx context.Context) error {
	first := !t.asked
	t.asked = true
	if first {
		t.p.did("session closed")
	}
	if t.p.handler != nil {
		select {
		case <-t.p.handler:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// closeErr is how the close was told: an observation after it sees it done.
	if first {
		return t.p.closeErr
	}
	return nil
}

func (t *startingTransport) Retire() {
	t.p.did("endpoint retired")
}

func (t *startingTransport) PublishLaunch(context.Context, []byte) (*clientport.PublishLaunchResult, error) {
	return &clientport.PublishLaunchResult{
		File:   "/launch.json",
		Digest: strings.Repeat("d", 64),
	}, nil
}

// repliedDigest digests a receipt as the desktop's wire spells it.
type repliedDigest struct{}

func (repliedDigest) CloseDigest(r connector.CloseReceipt) (string, error) {
	b := r.Binding
	sum := sha256.Sum256([]byte(`{"recovery":"` + r.Recovery + `","binding":{"buildId":"` + b.BuildID + `","profileId":"` + b.ProfileID +
		`","backendGeneration":"` + b.BackendGeneration + `","runtimeId":"` + b.RuntimeID +
		`","connectorGeneration":"` + b.ConnectorGeneration + `"},"closed":true}`))
	return hex.EncodeToString(sum[:]), nil
}

// started is the bridge over a real session.
func started(t *testing.T) (*Capability, *starting) {
	t.Helper()
	p := &starting{now: time.Unix(1900000000, 0)}
	lifetime, cancel := context.WithCancel(context.Background())
	var now clock.Clock = p
	service, err := sessioncap.New(sessioncap.Deps[struct{}]{
		Client:       identity.ChatGPT,
		Lifetime:     lifetime,
		Cancel:       computerfixture.Cancel(cancel),
		Admission:    fake.NewAdmission(),
		Clock:        now,
		Timers:       &fake.Timers{},
		Root:         p,
		OriginalStop: p,
		Restriction:  p,
		Settings:     p,
		Gate:         p,
		Home:         p,
		IDs:          p,
		Codec:        p,
		Parts:        p,
		Journal:      p,
		Observer:     p,

		Confirmations: sessioncap.NoConfirmations{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = service.Shutdown(context.Background())
	})
	closes := 0
	return New(Deps{
		Sessions:      service,
		Home:          p,
		LifecycleRoot: "/profile/launch",
		Publication: receipts(func(_ context.Context, generation uint64) (identity.Publication, error) {
			if generation != 3 {
				t.Error("the publication of another generation", generation)
			}
			return identity.Publication{
				Fence:              "9",
				StoreRevision:      "4",
				SettingsRevision:   "8",
				Generation:         "3",
				ApprovalDigest:     strings.Repeat("a", 64),
				PublishOperationID: "publication",
			}, p.publicationErr
		}),
		IDs:       freshIDs(func() string { closes++; return "close-" + strings.Repeat("x", closes) }),
		Digests:   repliedDigest{},
		Deadlines: systemclock.System{},
		Closes:    &sync.Mutex{},
		State:     &sync.Mutex{},
	}), p
}

// startSessions records what each operation was asked and answers with err.
type startSessions struct {
	err  error
	got  []any
	open connector.Opened
	// onClose runs inside Close, before it answers.
	onClose func(func(string) (string, error)) error
	// limit answers OpenLimit where a test has something to say of it.
	limit func(context.Context) (*time.Time, error)
}

func (s *startSessions) Open(_ context.Context, cmd connector.OpenCommand) (connector.Opened, error) {
	s.got = append(s.got, cmd)
	if s.err != nil {
		return connector.Opened{}, s.err
	}
	return s.open, nil
}

func (s *startSessions) OpenLimit(ctx context.Context) (*time.Time, error) {
	if s.limit != nil {
		return s.limit(ctx)
	}
	return nil, nil
}

func (s *startSessions) Settle(_ context.Context, clientGone bool) error {
	s.got = append(s.got, clientGone)
	return s.err
}

func (s *startSessions) Close(_ context.Context, params capabilityport.StartSessionsCloseParams) (string, error) {
	cmd := params.Command
	acknowledge := params.Acknowledge

	s.got = append(s.got, cmd)
	if s.onClose != nil {
		if err := s.onClose(acknowledge); err != nil {
			return "", err
		}
	}
	return "", s.err
}

func startRequest(operation, runtime string) capabilityport.StartSessionOpenParams {
	return capabilityport.StartSessionOpenParams{
		RequestID:           "request-" + operation,
		OperationID:         operation,
		RuntimeID:           runtime,
		ComputerGeneration:  3,
		ConnectorGeneration: 7,
		IntentDigest:        strings.Repeat("b", 64),
	}
}

// openFailure is the open's end as the start reads it.
func openFailure(t *testing.T, err error) domain.OpenError {
	t.Helper()
	var failed *domain.OpenError
	if !errors.As(err, &failed) {
		t.Fatal("not an open's end", err)
	}
	return *failed
}

// heldSessions is a sessions owner whose answers wait for the test. asked names each
// call that reached it.
type heldSessions struct {
	capabilityport.StartSessions
	asked  chan string
	answer chan error
	opens  atomic.Int32
	closes atomic.Int32
}

func (h *heldSessions) Open(_ context.Context, command connector.OpenCommand) (connector.Opened, error) {
	h.opens.Add(1)
	h.asked <- "open"
	if err := <-h.answer; err != nil {
		return connector.Opened{}, err
	}
	file, digest := "/launch.json", strings.Repeat("d", 64)
	return connector.Opened{
		LaunchFile:   &file,
		LaunchSHA256: &digest,
		Endpoint: connector.Endpoint{
			SocketPath: "/open.sock",
			Token:      strings.Repeat("A", 43),
			Binding: identity.Binding{
				BuildID:             "build",
				ProfileID:           "profile",
				BackendGeneration:   "backend",
				RuntimeID:           command.RuntimeID,
				ConnectorGeneration: command.ConnectorGeneration,
			},
		},
	}, nil
}

func (h *heldSessions) Close(_ context.Context, params capabilityport.StartSessionsCloseParams) (string, error) {
	acknowledge := params.Acknowledge

	h.closes.Add(1)
	h.asked <- "close"
	if err := <-h.answer; err != nil {
		return "", err
	}
	_, err := acknowledge("settled")
	return "settled", err
}

// holding is the bridge over a sessions owner that answers when told to.
func holding(t *testing.T) (*Capability, *heldSessions) {
	t.Helper()
	s, _ := started(t)
	owner := &heldSessions{
		StartSessions: s.Sessions,
		asked:         make(chan string, 8),
		answer:        make(chan error),
	}
	s.Sessions = owner
	return s, owner
}

func (s *Capability) openAside(request capabilityport.StartSessionOpenParams) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := s.Open(context.Background(), request)
		done <- err
	}()
	return done
}

// unasked is the answer of a call which must not reach the sessions owner.
func unasked[T any](t *testing.T, owner *heldSessions, done <-chan T) T {
	t.Helper()
	select {
	case answer := <-done:
		return answer
	case call := <-owner.asked:
		t.Fatal("a second call was sent: " + call)
		panic("unreachable")
	}
}

// openedAs is a slot opened under a binding, with its launch contract.
func openedAs(binding identity.Binding) connector.Opened {
	file, digest := "/launch.json", strings.Repeat("d", 64)
	return connector.Opened{
		LaunchFile:   &file,
		LaunchSHA256: &digest,
		Endpoint: connector.Endpoint{
			SocketPath: "/open.sock",
			Token:      strings.Repeat("A", 43),
			Binding:    binding,
		},
	}
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}

type receipts func(context.Context, uint64) (identity.Publication, error)

func (f receipts) Acknowledged(ctx context.Context, generation uint64) (identity.Publication, error) {
	return f(ctx, generation)
}
