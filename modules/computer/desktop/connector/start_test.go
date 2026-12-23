package connector

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/app/services/session"
	"github.com/legrch/farol/modules/computer/domain/authority"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/ledger"
	"github.com/legrch/farol/pkg/fake"
)

// starting is every port of one real session owner, so that the slot is the
// only state of these tests. log keeps what was done, in order.
type starting struct {
	client.ConnectorObserver[struct{}]
	log                            []string
	ownerErr, publishErr, closeErr error
	served, idErr, publicationErr  error
}

func (p *starting) did(name string) { p.log = append(p.log, name) }

func (p *starting) count(name string) (n int) {
	for _, entry := range p.log {
		if entry == name {
			n++
		}
	}
	return n
}

// WithSnapshot reads no live participant: the next open admits a new one.
func (p *starting) WithSnapshot(_ context.Context, _ string, inspect func(port.AccessSnapshot) error) error {
	return inspect(port.AccessSnapshot{})
}
func (p *starting) Claim(string) error                              { return nil }
func (p *starting) DetachRenewal(struct{})                          {}
func (p *starting) Resumable() bool                                 { return true }
func (p *starting) WithdrawConnector(context.Context, string) error { return nil }
func (p *starting) StopRestricted(context.Context) (bool, error)    { return false, nil }
func (p *starting) SettingsCurrent(context.Context, domain.Publication) error {
	return nil
}
func (p *starting) RefreshApproval(context.Context) error { return nil }
func (p *starting) WithApproval(_ context.Context, _ domain.Publication, inspect func(*authority.Approval) error) error {
	return inspect(&authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, FilePolicy: authority.RootScopedFiles,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/w", Access: authority.WriteAccess}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork,
		Commands: authority.NoCommands, ExpiresAt: time.Unix(1900000000, 0).Add(time.Hour)})
}
func (p *starting) HoldPublication(fn func() error) error { return fn() }
func (p *starting) Identity() client.ConnectorIdentity {
	return client.ConnectorIdentity{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
}
func (p *starting) Composition() client.ConnectorComposition { return client.ConnectorComposition{} }
func (p *starting) Ledger() repo.ConnectorLedger             { return settledLedger{} }
func (p *starting) NewID() (string, error)                   { return "participant", p.idErr }
func (p *starting) ValidLifecycleRoot(string) bool           { return true }
func (p *starting) ValidEndpoint(domain.Endpoint) bool       { return true }
func (p *starting) ValidOpened(domain.Opened) bool           { return true }
func (p *starting) EncodeLaunch(domain.Opened, string, string) ([]byte, error) {
	return []byte("launch"), nil
}
func (p *starting) Guard(repo.ConnectorHost, domain.Publication, uint64) (struct{}, capability.ConnectorRevocation) {
	return struct{}{}, p
}
func (p *starting) Owner(struct{}, repo.ConnectorLaunch) (capability.ConnectorParticipant, error) {
	return p, p.ownerErr
}
func (p *starting) Route(struct{}, *session.Slot[struct{}], capability.ConnectorExecutionCeiling) (*domain.CodexRead, error) {
	return nil, nil
}
func (p *starting) Start(_ context.Context, _ struct{}, binding domain.Binding) (client.ConnectorTransport, error) {
	return &startingTransport{p: p, binding: binding}, nil
}
func (p *starting) AttachRenewal(struct{})                               {}
func (p *starting) Renew(context.Context, struct{}) error                { return nil }
func (p *starting) Publish(context.Context) error                        { p.did("publish"); return p.publishErr }
func (p *starting) Resume(context.Context) error                         { p.did("publish"); return p.publishErr }
func (p *starting) Reconnect(context.Context) (*peer.TaskBinding, error) { return nil, nil }
func (p *starting) ExecutionCeiling(context.Context) (*capability.ConnectorExecutionCeiling, error) {
	return &capability.ConnectorExecutionCeiling{}, nil
}
func (p *starting) Withdraw(context.Context) error                     { return nil }
func (p *starting) WithdrawOriginalStop(context.Context, string) error { return nil }
func (p *starting) Release(context.Context) error                      { return nil }
func (p *starting) ConfirmOwnerStop(context.Context) error             { return nil }

// Close is the slot guard's.
func (p *starting) Close() {}

type settledLedger struct{}

func (settledLedger) RecoveryDisposition(context.Context, bool) (ledger.Disposition, error) {
	return ledger.SettledLedger, nil
}
func (settledLedger) ReserveRecovery(context.Context) (bool, error) { return true, nil }
func (settledLedger) ReleaseRecovery()                              {}

type startingTransport struct {
	p       *starting
	binding domain.Binding
}

func (t *startingTransport) Endpoint() domain.Endpoint {
	return domain.Endpoint{Binding: t.binding, SocketPath: "/open.sock", Token: strings.Repeat("A", 43)}
}
func (t *startingTransport) Close(context.Context) error {
	t.p.did("session closed")
	return t.p.closeErr
}
func (t *startingTransport) PublishLaunch(context.Context, []byte) (string, string, error) {
	return "/launch.json", strings.Repeat("d", 64), nil
}

// started is the adapter over a real session service.
func started(t *testing.T) (*StartSession, *starting) {
	t.Helper()
	p := &starting{}
	lifetime, cancel := context.WithCancel(context.Background())
	var clock port.Clock = fake.Clock{At: time.Unix(1900000000, 0)}
	service, err := session.New(session.Dependencies[struct{}]{Lifetime: lifetime, Cancel: cancel, Admission: &connectorOpenAdmission{},
		Clock: clock, Timers: &fake.Timers{}, Root: p, Restriction: p, Unavailable: func() error { return errors.New("unavailable") },
		Settings: p, Gate: p, Home: p, IDs: p, Codec: p, Parts: p, Journal: p, Observer: p})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = service.Shutdown(context.Background(), session.ShutdownCommand{})
	})
	closes := 0
	return &StartSession{Host: Host{Sessions: service, Home: p}, LifecycleRoot: "/profile/launch",
		Publication: func(_ context.Context, generation uint64) (domain.Publication, error) {
			if generation != 3 {
				t.Error("the publication of another generation", generation)
			}
			return domain.Publication{Fence: "9", StoreRevision: "4", SettingsRevision: "8", Generation: "3",
				ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publication"}, p.publicationErr
		},
		NewID:  func() (string, error) { closes++; return "close-" + strings.Repeat("x", closes), p.idErr },
		Served: func(context.Context) error { p.did("chat closed"); return p.served },
	}, p
}

func startRequest(operation, runtime string) capability.OpenRequest {
	return capability.OpenRequest{RequestID: "request-" + operation, OperationID: operation, RuntimeID: runtime, ComputerGeneration: 3,
		ConnectorGeneration: 7, IntentDigest: strings.Repeat("b", 64), ChallengeSHA256: strings.Repeat("c", 64)}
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

func TestAStartOpensAndClosesTheRealSession(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	if _, open := s.Binding(); open {
		t.Fatal("nothing was opened")
	}
	opened, err := s.Open(ctx, startRequest("open", "first"))
	if err != nil || opened != (capability.Opened{LaunchFile: "/launch.json", LaunchSHA256: strings.Repeat("d", 64)}) {
		t.Fatal(opened, err)
	}
	want := domain.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "first", ConnectorGeneration: "7"}
	if binding, open := s.Binding(); !open || binding != want {
		t.Fatal(binding, open)
	}
	if _, err := s.Open(ctx, startRequest("second", "second")); openFailure(t, err) != (domain.OpenError{Code: codeBusy}) || p.count("publish") != 1 {
		t.Fatal("a second open beside the first", err)
	}
	closure, err := s.Close(ctx)
	if err != nil || closure != (capability.SessionClosure{Closed: true, Binding: want, Recovery: "settled"}) {
		t.Fatal(closure, err)
	}
	if got := p.log[1:]; !slices.Equal(got, []string{"chat closed", "session closed"}) {
		t.Fatal("what is served is closed first", got)
	}
	if _, open := s.Binding(); open {
		t.Fatal("the closed session is still named")
	}
	// Nothing open is no error, and what is served is still closed.
	if again, err := s.Close(ctx); err != nil || again != (capability.SessionClosure{}) || p.count("chat closed") != 2 {
		t.Fatal(again, err, p.log)
	}
	// A recovery names exactly the last closure, once.
	recovery := startRequest("recovery", "second")
	other := want
	other.RuntimeID = "another"
	recovery.RecoveryFrom = &other
	if _, err := s.Open(ctx, recovery); openFailure(t, err) != (domain.OpenError{Code: codeRecovery}) || p.count("publish") != 1 {
		t.Fatal("a recovery of another session", err)
	}
	recovery.RecoveryFrom = &want
	if _, err := s.Open(ctx, recovery); err != nil || p.count("publish") != 2 {
		t.Fatal("the recovery of the closed session", err)
	}
	if !s.consumed {
		t.Fatal("the closure can be used again")
	}
}

func TestEveryFailedOpenKeepsItsClass(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		break_ func(*starting, *capability.OpenRequest)
		want   domain.OpenError
		// next is the code of the following open, empty where it is let through.
		next string
	}{
		"no publication": {func(p *starting, _ *capability.OpenRequest) {
			p.publicationErr = errors.New("SECURE_MCP_WORKSPACE_REQUIRED")
		},
			domain.OpenError{Code: "SECURE_MCP_WORKSPACE_REQUIRED"}, ""},
		"a request of no shape": {func(_ *starting, r *capability.OpenRequest) { r.IntentDigest = "short" },
			domain.OpenError{Code: codeInvalidOpen}, ""},
		"refused before publication": {func(p *starting, _ *capability.OpenRequest) { p.ownerErr = errors.New("no owner") },
			domain.OpenError{Code: codeRefused, Classified: true}, codeRefused},
		// A refusal of the publication itself leaves the slot behind: the desktop
		// cannot tell it from a lost one.
		"a refused publication": {func(p *starting, _ *capability.OpenRequest) {
			p.publishErr = &authority.Failure{Code: "COMPUTER_AUTHORITY_REFUSED"}
		}, domain.OpenError{Code: "connector_open_unconfirmed", Unknown: true}, codeBusy},
		"a lost publication": {func(p *starting, _ *capability.OpenRequest) { p.publishErr = errors.New("lost") },
			domain.OpenError{Code: "connector_open_unconfirmed", Unknown: true}, codeBusy},
	} {
		s, p := started(t)
		request := startRequest("open", "first")
		test.break_(p, &request)
		if _, err := s.Open(ctx, request); openFailure(t, err) != test.want {
			t.Fatal(name, err)
		}
		if _, open := s.Binding(); open {
			t.Fatal(name, "a failed open names a session")
		}
		published := p.count("publish")
		p.publicationErr, p.ownerErr, p.publishErr = nil, nil, nil
		_, err := s.Open(ctx, startRequest("next", "second"))
		switch {
		case test.next == "" && err != nil:
			t.Fatal(name, "nothing was sent and the next open is refused", err)
		case test.next != "" && (openFailure(t, err) != (domain.OpenError{Code: test.next}) || p.count("publish") != published):
			t.Fatal(name, "asked again", err)
		}
		closure, err := s.Close(ctx)
		switch {
		case test.want.Unknown && (!errors.Is(err, errCloseUnconfirmed) || closure.Closed || p.count("chat closed") != 1):
			t.Fatal(name, "a close over an unknown open", closure, err)
		case !test.want.Unknown && err != nil:
			t.Fatal(name, err)
		}
	}
}

func TestAnOpenWithoutItsLaunchContractIsUnknown(t *testing.T) {
	s, _ := started(t)
	s.Host.Sessions = &hostSessions{open: &session.OpenResult{}}
	if _, err := s.Open(context.Background(), startRequest("open", "first")); !openFailure(t, err).Unknown {
		t.Fatal(err)
	}
	if _, err := s.Close(context.Background()); !errors.Is(err, errCloseUnconfirmed) {
		t.Fatal(err)
	}
}

func TestAFailedCloseIsNeverAskedAgain(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	// Nothing is sent without its identity, so the close may be asked again.
	p.idErr = errors.New("no entropy")
	if _, err := s.Close(ctx); err == nil || p.count("session closed") != 0 {
		t.Fatal(err, p.log)
	}
	p.idErr, p.closeErr = nil, errors.New("lost")
	if closure, err := s.Close(ctx); err == nil || closure.Closed {
		t.Fatal(closure, err)
	}
	if _, open := s.Binding(); !open {
		t.Fatal("a session not known to be closed is forgotten")
	}
	if _, err := s.Close(ctx); !errors.Is(err, errCloseUnconfirmed) || p.count("session closed") != 1 {
		t.Fatal("asked again", err, p.log)
	}
}

func TestTheSessionIsClosedWhereWhatItServesDoesNot(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	p.served = errors.New("chat left open")
	closure, err := s.Close(ctx)
	if !errors.Is(err, p.served) || !closure.Closed || p.count("session closed") != 1 {
		t.Fatal(closure, err, p.log)
	}
}

// timed records what was left of each close's own bound.
type timed struct {
	Sessions
	left []time.Duration
}

func (s *timed) Close(ctx context.Context, command session.CloseCommand) (*session.CloseResult, error) {
	deadline, bounded := ctx.Deadline()
	if !bounded || ctx.Err() != nil {
		return nil, errors.New("closed under no bound of its own")
	}
	s.left = append(s.left, time.Until(deadline))
	return s.Sessions.Close(ctx, command)
}

// unending waits for its context to end, as a chat or a publication which does
// not answer.
func unending(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestWhatIsServedDoesNotHoldTheCloseWithoutALimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s, p := started(t)
		if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
			t.Fatal(err)
		}
		watched := &timed{Sessions: s.Host.Sessions}
		s.Host.Sessions, s.Served = watched, unending
		began := time.Now()
		closure, err := s.Close(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || !closure.Closed || p.count("session closed") != 1 {
			t.Fatal(closure, err, p.log)
		}
		if waited := time.Since(began); waited != servedBound || !slices.Equal(watched.left, []time.Duration{closeBound}) {
			t.Fatal(waited, watched.left)
		}
	})
}

func TestAPublicationThatDoesNotAnswerSendsNoOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s, p := started(t)
		published := s.Publication
		s.Publication = func(ctx context.Context, _ uint64) (domain.Publication, error) {
			return domain.Publication{}, unending(ctx)
		}
		began := time.Now()
		_, err := s.Open(ctx, startRequest("open", "first"))
		if failed := openFailure(t, err); failed.Unknown || failed.Classified || p.count("publish") != 0 {
			t.Fatal(failed, p.log)
		}
		if waited := time.Since(began); waited != publishBound {
			t.Fatal(waited)
		}
		s.Publication = published
		if _, err := s.Open(ctx, startRequest("next", "second")); err != nil {
			t.Fatal("nothing was sent and the next open is refused", err)
		}
	})
}
