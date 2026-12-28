package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/pkg/fake"
)

// starting is every port of one real session owner, so that the slot is the
// only state of these tests. log keeps what was done, in order.
type starting struct {
	client.ConnectorObserver[struct{}]
	log                            []string
	ownerErr, publishErr, closeErr error
	publicationErr                 error
	settingsErr, refreshErr        error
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
	if p.unreadable != nil {
		return p.unreadable
	}
	out := port.AccessSnapshot{}
	if p.live {
		out.Participant = &authority.Participant{}
	}
	return inspect(out)
}
func (p *starting) Claim(string) error     { return nil }
func (p *starting) DetachRenewal(struct{}) {}
func (p *starting) Resumable() bool        { return true }
func (p *starting) WithdrawConnector(context.Context, string) error {
	p.did("revoked")
	if p.withdrawErr == nil {
		p.live = false
	}
	return p.withdrawErr
}
func (p *starting) StopRestricted(context.Context) (bool, error) { return false, nil }
func (p *starting) SettingsCurrent(context.Context, domain.Publication) error {
	return p.settingsErr
}
func (p *starting) RefreshApproval(context.Context) error { return p.refreshErr }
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
func (p *starting) NewID() (string, error)                   { return "participant", nil }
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
func (p *starting) Withdraw(ctx context.Context) error                 { return ctx.Err() }
func (p *starting) WithdrawOriginalStop(context.Context, string) error { return nil }
func (p *starting) ValidateOriginalStopConnector(context.Context, string, string, string, string, string) error {
	return nil
}
func (p *starting) Release(context.Context) error          { return nil }
func (p *starting) ConfirmOwnerStop(context.Context) error { return nil }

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
	// asked: the one close was asked, and every later call observes it.
	asked bool
}

func (t *startingTransport) Endpoint() domain.Endpoint {
	return domain.Endpoint{Binding: t.binding, SocketPath: "/open.sock", Token: strings.Repeat("A", 43)}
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
func (t *startingTransport) Retire() { t.p.did("endpoint retired") }
func (t *startingTransport) PublishLaunch(context.Context, []byte) (string, string, error) {
	return "/launch.json", strings.Repeat("d", 64), nil
}

// started is the adapter over a real session service.
func started(t *testing.T) (*StartSession, *starting) {
	t.Helper()
	p := &starting{now: time.Unix(1900000000, 0)}
	lifetime, cancel := context.WithCancel(context.Background())
	var clock port.Clock = p
	service, err := session.New(session.Dependencies[struct{}]{Lifetime: lifetime, Cancel: cancel, Admission: &connectorOpenAdmission{},
		Clock: clock, Timers: &fake.Timers{}, Root: p, OriginalStop: p, Restriction: p, Unavailable: func() error { return errors.New("unavailable") },
		Settings: p, Gate: p, Home: p, IDs: p, Codec: p, Parts: p, Journal: p, Observer: p, Digests: digestDouble{}})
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
		NewID: func() string { closes++; return "close-" + strings.Repeat("x", closes) },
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
	if last := s.Last(); last != (domain.Session{}) {
		t.Fatal("a session of no open", last)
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
	if last := s.Last(); last != (domain.Session{Binding: want, Open: true}) {
		t.Fatal(last)
	}
	closure, err := s.Close(ctx, capability.CloseOrder{Ended: domain.EndedByChange, ClientGone: true})
	if last := s.Last(); last != (domain.Session{Binding: want, Ended: domain.EndedByChange}) {
		t.Fatal(last)
	}
	if err != nil || closure.OperationID != "close-x" || len(closure.Digest) != 64 {
		t.Fatal(closure, err)
	}
	closure.OperationID, closure.Digest = "", ""
	if closure != (capability.SessionClosure{Closed: true, Binding: want, Recovery: "settled"}) {
		t.Fatal(closure)
	}
	// The order's proof that the client is gone reaches the endpoint.
	if got := p.log[1:]; !slices.Equal(got, []string{"session closed", "endpoint retired"}) {
		t.Fatal("one close", got)
	}
	if _, open := s.Binding(); open {
		t.Fatal("the closed session is still named")
	}
	// Nothing open is no error, and nothing is asked.
	if again, err := s.Close(ctx, capability.CloseOrder{}); err != nil || again != (capability.SessionClosure{}) || p.count("session closed") != 1 {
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
			domain.OpenError{Code: codeRefused}, ""},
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
		closure, err := s.Close(ctx, capability.CloseOrder{})
		switch {
		case test.want.Unknown && (!errors.Is(err, errCloseUnconfirmed) || closure.Closed || p.count("session closed") != 0):
			t.Fatal(name, "a close over an unknown open", closure, err)
		case !test.want.Unknown && err != nil:
			t.Fatal(name, err)
		}
	}
}

// failure is a port's failure with a code of its own.
type coded string

func (c coded) Error() string { return "refused: " + string(c) }
func (c coded) Code() string  { return string(c) }

// What fails before the publication leaves nothing behind: the owner's Stop has
// nothing to close and the next open is made.
func TestAnOpenThatPublishedNothingBlocksNothing(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		break_ func(*starting)
		code   string
	}{
		"the settings are not current": {func(p *starting) { p.settingsErr = coded("SECURE_MCP_WORKSPACE_REQUIRED") },
			"SECURE_MCP_WORKSPACE_REQUIRED"},
		"the approval is not refreshed": {func(p *starting) { p.refreshErr = errors.New("no approval") }, codeRefused},
		"no participant owner":          {func(p *starting) { p.ownerErr = errors.New("no owner") }, codeRefused},
	} {
		s, p := started(t)
		test.break_(p)
		if _, err := s.Open(ctx, startRequest("open", "first")); openFailure(t, err) != (domain.OpenError{Code: test.code}) {
			t.Fatal(name, err)
		}
		if closure, err := s.Close(ctx, capability.CloseOrder{Ended: domain.EndedByOwner}); err != nil || closure.Closed {
			t.Fatal(name, "the owner's Stop", closure, err)
		}
		p.settingsErr, p.refreshErr, p.ownerErr = nil, nil, nil
		if _, err := s.Open(ctx, startRequest("next", "second")); err != nil {
			t.Fatal(name, "nothing was published and the next open is refused", err)
		}
	}
}

// The open beyond the window's limit is refused by its own code, and time alone
// opens the way again.
func TestTheOpenBeyondTheLimitBlocksNothing(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	for n := range session.OpenBurst {
		if _, err := s.Open(ctx, startRequest("open-"+strconv.Itoa(n), "run-"+strconv.Itoa(n))); err != nil {
			t.Fatal(n, err)
		}
		if _, err := s.Close(ctx, capability.CloseOrder{}); err != nil {
			t.Fatal(n, err)
		}
	}
	if _, err := s.Open(ctx, startRequest("beyond", "beyond")); openFailure(t, err) != (domain.OpenError{Code: capability.CodeStartLimit}) {
		t.Fatal(err)
	}
	if _, err := s.Close(ctx, capability.CloseOrder{Ended: domain.EndedByOwner}); err != nil {
		t.Fatal("the owner's Stop", err)
	}
	p.now = p.now.Add(session.OpenWindow)
	if _, err := s.Open(ctx, startRequest("later", "later")); err != nil {
		t.Fatal("the window passed and the open is refused", err)
	}
}

// An open that may have published blocks every open and close until the owner's
// Stop reads that no participant of it is live. It asks neither of the two again,
// and revokes a participant which is still read once.
func TestTheOwnersStopIsTheWayOutOfAnUnknownOpenOrClose(t *testing.T) {
	ctx := context.Background()
	lost := errors.New("lost")
	owner := capability.CloseOrder{Ended: domain.EndedByOwner}
	for name, test := range map[string]struct {
		break_ func(*starting)
		closes bool
	}{
		"a lost publication": {func(p *starting) { p.publishErr = lost }, false},
		"a lost close":       {func(p *starting) { p.closeErr = lost }, true},
	} {
		s, p := started(t)
		test.break_(p)
		_, err := s.Open(ctx, startRequest("open", "first"))
		if test.closes {
			if err != nil {
				t.Fatal(name, err)
			}
			if _, err := s.Close(ctx, capability.CloseOrder{}); err == nil {
				t.Fatal(name, "a lost close was told as closed")
			}
		} else if !openFailure(t, err).Unknown {
			t.Fatal(name, err)
		}
		// No other close lets go of it.
		if _, err := s.Close(ctx, capability.CloseOrder{Ended: domain.EndedByLoss}); !errors.Is(err, errCloseUnconfirmed) {
			t.Fatal(name, err)
		}
		// Nor the owner's Stop while a participant is live, its revocation not
		// taken, or cannot be read.
		p.withdrawErr = lost
		for _, held := range []func(){func() { p.live = true }, func() { p.live, p.unreadable = false, lost }} {
			held()
			if _, err := s.Close(ctx, owner); !errors.Is(err, errCloseUnconfirmed) {
				t.Fatal(name, "let go of", err)
			}
			if _, err := s.Open(ctx, startRequest("held", "second")); openFailure(t, err) != (domain.OpenError{Code: codeBusy}) {
				t.Fatal(name, err)
			}
		}
		p.unreadable = nil
		if p.count("revoked") != 1 {
			t.Fatal(name, "revocations", p.log)
		}
		asked := p.count("session closed")
		if closure, err := s.Close(ctx, owner); err != nil || closure.Closed {
			t.Fatal(name, closure, err)
		}
		// A close that was asked is not asked again; one that never was is, once.
		if want := 1; p.count("session closed") > want || test.closes && p.count("session closed") != asked {
			t.Fatal(name, p.log)
		}
		if _, open := s.Binding(); open || s.Last() != (domain.Session{}) {
			t.Fatal(name, "a session is still named", s.Last())
		}
		published := p.count("publish")
		p.publishErr, p.closeErr = nil, nil
		if _, err := s.Open(ctx, startRequest("next", "third")); err != nil || p.count("publish") != published+1 {
			t.Fatal(name, "after the owner's Stop", err, p.log)
		}
	}
}

// A request that outlives the close's bound keeps the session: the owner's Stop
// awaits it, and only once it ended asks the revocation the close never wrote.
func TestTheOwnersStopSettlesACloseThatRanOutOfTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s, p := started(t)
		if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
			t.Fatal(err)
		}
		p.handler, p.live = make(chan struct{}), true
		if closure, err := s.Close(ctx, capability.CloseOrder{}); err == nil || closure.Closed {
			t.Fatal("a close over a live handler", closure, err)
		}
		owner := capability.CloseOrder{Ended: domain.EndedByOwner, ClientGone: true}
		if _, err := s.Close(ctx, owner); !errors.Is(err, errCloseUnconfirmed) || p.count("revoked") != 0 || p.count("endpoint retired") != 0 {
			t.Fatal("let go of a session whose handler lives", err, p.log)
		}
		close(p.handler)
		if closure, err := s.Close(ctx, owner); err != nil || closure.Closed {
			t.Fatal(closure, err, p.log)
		}
		if p.live || p.count("revoked") != 1 || p.count("endpoint retired") != 1 || p.count("session closed") != 1 {
			t.Fatal(p.log)
		}
		if _, err := s.Open(ctx, startRequest("next", "second")); err != nil {
			t.Fatal("after the owner's Stop", err)
		}
	})
}

// A revocation of the retained participant that ends unknown refuses the open
// and needs no Stop: each later open reads the journal, asks no second
// revocation, and goes on once the participant is gone.
func TestAnUnacknowledgedRevocationIsReadAgainByTheNextOpen(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(ctx, capability.CloseOrder{}); err != nil {
		t.Fatal(err)
	}
	p.live, p.withdrawErr = true, errors.New("lost")
	if _, err := s.Open(ctx, startRequest("next", "second")); openFailure(t, err).Unknown {
		t.Fatal("an open which published nothing", err)
	}
	if closure, err := s.Close(ctx, capability.CloseOrder{Ended: domain.EndedByOwner}); err != nil || closure.Closed {
		t.Fatal("the owner's Stop", closure, err)
	}
	if _, err := s.Open(ctx, startRequest("held", "third")); openFailure(t, err) != (domain.OpenError{Code: codeRefused}) {
		t.Fatal("over a participant still read", err)
	}
	p.live = false
	// The open which still read it live asked one revocation more; this one
	// reads it gone and asks none.
	if _, err := s.Open(ctx, startRequest("later", "fourth")); err != nil || p.count("revoked") != 2 || p.count("publish") != 2 {
		t.Fatal(err, p.log)
	}
}

func TestAnOpenWithoutItsLaunchContractIsUnknown(t *testing.T) {
	s, _ := started(t)
	s.Host.Sessions = &hostSessions{open: &session.OpenResult{}}
	if _, err := s.Open(context.Background(), startRequest("open", "first")); !openFailure(t, err).Unknown {
		t.Fatal(err)
	}
	if _, err := s.Close(context.Background(), capability.CloseOrder{}); !errors.Is(err, errCloseUnconfirmed) {
		t.Fatal(err)
	}
}

func TestAFailedCloseIsNeverAskedAgain(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	p.closeErr = errors.New("lost")
	if closure, err := s.Close(ctx, capability.CloseOrder{}); err == nil || closure.Closed {
		t.Fatal(closure, err)
	}
	if _, open := s.Binding(); !open {
		t.Fatal("a session not known to be closed is forgotten")
	}
	if _, err := s.Close(ctx, capability.CloseOrder{}); !errors.Is(err, errCloseUnconfirmed) || p.count("session closed") != 1 {
		t.Fatal("asked again", err, p.log)
	}
}

// The journal of an original stop is handed what the session acknowledged, and
// the session proves it: the digest is that of the reply's wire bytes, which is
// what the desktop digests.
func TestACloseUnderAnOriginalStopIsProvenByTheSession(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	proofs := s.Host.Sessions.(*session.Service[struct{}])
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	closure, err := s.Close(ctx, capability.CloseOrder{OriginalStopParent: "parent"})
	if err != nil || !closure.Closed {
		t.Fatal(closure, err)
	}
	reply := `{"recovery":"settled","binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend",` +
		`"runtimeId":"first","connectorGeneration":"7"},"closed":true}`
	sum := sha256.Sum256([]byte(reply))
	if closure.Digest != hex.EncodeToString(sum[:]) {
		t.Fatal("another digest than the desktop's", closure.Digest)
	}
	if _, err := proofs.VerifyOriginalClose(ctx, session.VerifyOriginalCloseQuery{ParentID: "parent",
		OperationID: closure.OperationID, ReceiptDigest: closure.Digest,
		BackendGeneration: closure.Binding.BackendGeneration, RuntimeID: closure.Binding.RuntimeID}); err != nil {
		t.Fatal("the session does not prove its own close", err)
	}
	if p.count("session closed") != 1 {
		t.Fatal(p.log)
	}
}

func TestAParentWithoutAnOpenSessionSendsNothing(t *testing.T) {
	ctx := context.Background()
	parent := capability.CloseOrder{OriginalStopParent: "parent"}
	s, p := started(t)
	if closure, err := s.Close(ctx, parent); !errors.Is(err, errStopAbsent) || closure.Closed || len(p.log) != 0 {
		t.Fatal(closure, err, p.log)
	}
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	p.closeErr = errors.New("lost")
	if _, err := s.Close(ctx, parent); err == nil {
		t.Fatal("a lost close was told as closed")
	}
	log := slices.Clone(p.log)
	if _, err := s.Close(ctx, parent); !errors.Is(err, errCloseUnconfirmed) || !slices.Equal(p.log, log) {
		t.Fatal("asked again", err, p.log)
	}
}

// closes records what each close asked of the sessions owner.
type closes struct {
	Sessions
	commands []session.CloseCommand
}

func (c *closes) Close(ctx context.Context, command session.CloseCommand) (*session.CloseResult, error) {
	c.commands = append(c.commands, command)
	return c.Sessions.Close(ctx, command)
}

func TestTheOrderOfACloseReachesTheSession(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		order                capability.CloseOrder
		ordinary, ownerStops bool
		parent               string
	}{
		"any other":      {ordinary: true},
		"the owner's":    {order: capability.CloseOrder{Ended: domain.EndedByOwner}, ownerStops: true},
		"under a parent": {order: capability.CloseOrder{OriginalStopParent: "parent"}, ordinary: true, parent: "parent"},
	} {
		s, _ := started(t)
		asked := &closes{Sessions: s.Host.Sessions}
		s.Host.Sessions = asked
		if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
			t.Fatal(name, err)
		}
		if _, err := s.Close(ctx, test.order); err != nil || len(asked.commands) != 1 {
			t.Fatal(name, err)
		}
		if got := asked.commands[0]; got.Ordinary != test.ordinary || got.OwnerStop != test.ownerStops ||
			got.OriginalStopParent != test.parent {
			t.Fatal(name, got.Ordinary, got.OwnerStop, got.OriginalStopParent)
		}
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

func TestACloseHasABoundOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s, p := started(t)
		if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
			t.Fatal(err)
		}
		watched := &timed{Sessions: s.Host.Sessions}
		s.Host.Sessions = watched
		closure, err := s.Close(ctx, capability.CloseOrder{})
		if err != nil || !closure.Closed || p.count("session closed") != 1 {
			t.Fatal(closure, err, p.log)
		}
		if !slices.Equal(watched.left, []time.Duration{closeBound}) {
			t.Fatal(watched.left)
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

// held is a sessions owner whose answers wait for the test. asked names each
// call that reached it.
type held struct {
	Sessions
	asked         chan string
	answer        chan error
	opens, closes atomic.Int32
}

func (h *held) Open(_ context.Context, command session.OpenCommand) (*session.OpenResult, error) {
	h.opens.Add(1)
	h.asked <- "open"
	if err := <-h.answer; err != nil {
		return nil, err
	}
	file, digest := "/launch.json", strings.Repeat("d", 64)
	return &session.OpenResult{Opened: domain.Opened{LaunchFile: &file, LaunchSHA256: &digest,
		Endpoint: domain.Endpoint{SocketPath: "/open.sock", Token: strings.Repeat("A", 43), Binding: domain.Binding{
			BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: command.RuntimeID,
			ConnectorGeneration: command.ConnectorGeneration}}}}, nil
}

func (h *held) Close(_ context.Context, command session.CloseCommand) (*session.CloseResult, error) {
	h.closes.Add(1)
	h.asked <- "close"
	if err := <-h.answer; err != nil {
		return nil, err
	}
	_, err := command.Acknowledge("settled")
	return &session.CloseResult{Recovery: "settled"}, err
}

// holding is the adapter over a sessions owner that answers when told to.
func holding(t *testing.T) (*StartSession, *held) {
	t.Helper()
	s, _ := started(t)
	owner := &held{Sessions: s.Host.Sessions, asked: make(chan string, 8), answer: make(chan error)}
	s.Host.Sessions = owner
	return s, owner
}

type closing struct {
	closure capability.SessionClosure
	err     error
}

func (s *StartSession) closeAside() <-chan closing {
	done := make(chan closing, 1)
	go func() {
		closure, err := s.Close(context.Background(), capability.CloseOrder{})
		done <- closing{closure, err}
	}()
	return done
}

func (s *StartSession) openAside(request capability.OpenRequest) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := s.Open(context.Background(), request)
		done <- err
	}()
	return done
}

// unasked is the answer of a call which must not reach the sessions owner.
func unasked[T any](t *testing.T, owner *held, done <-chan T) T {
	t.Helper()
	select {
	case answer := <-done:
		return answer
	case call := <-owner.asked:
		t.Fatal("a second call was sent: " + call)
		panic("unreachable")
	}
}

func TestNothingIsSentBesideAnOpenUnderWay(t *testing.T) {
	s, owner := holding(t)
	first := s.openAside(startRequest("open", "first"))
	<-owner.asked
	err := unasked(t, owner, s.openAside(startRequest("second", "second")))
	if openFailure(t, err) != (domain.OpenError{Code: codeBusy}) {
		t.Fatal(err)
	}
	closed := unasked(t, owner, s.closeAside())
	if !errors.Is(closed.err, errCloseUnconfirmed) || closed.closure.Closed {
		t.Fatal(closed.closure, closed.err)
	}
	owner.answer <- nil
	if err := <-first; err != nil || owner.opens.Load() != 1 || owner.closes.Load() != 0 {
		t.Fatal(err, owner.opens.Load(), owner.closes.Load())
	}
}

// A second close waits for the one under way, and then has nothing to close or
// nothing it may ask again.
func TestASecondCloseSendsNothing(t *testing.T) {
	for name, lost := range map[string]error{"confirmed": nil, "lost": errors.New("lost")} {
		s, owner := holding(t)
		opened := s.openAside(startRequest("open", "first"))
		<-owner.asked
		owner.answer <- nil
		if err := <-opened; err != nil {
			t.Fatal(name, err)
		}
		first := s.closeAside()
		<-owner.asked
		second := s.closeAside()
		// Nothing says that the second call has reached the lock, so it is given
		// a moment in which it must not answer.
		select {
		case answered := <-second:
			t.Fatal(name, "answered while the first close was under way", answered.closure, answered.err)
		case <-time.After(50 * time.Millisecond):
		}
		owner.answer <- lost
		one, two := <-first, unasked(t, owner, second)
		if (one.err == nil) != (lost == nil) || one.closure.Closed != (lost == nil) {
			t.Fatal(name, one.closure, one.err)
		}
		if two.closure.Closed || (lost == nil && two.err != nil) || (lost != nil && !errors.Is(two.err, errCloseUnconfirmed)) {
			t.Fatal(name, two.closure, two.err)
		}
		if owner.closes.Load() != 1 {
			t.Fatal(name, owner.closes.Load())
		}
	}
}

// The limit question waits behind the session's work for limitBound at most: a
// start that has no answer goes on to the Open, which decides.
func TestTheLimitQuestionIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sessions := &hostSessions{limit: func(ctx context.Context) (*session.OpenLimitResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		s := &StartSession{Host: Host{Sessions: sessions}}
		began := time.Now()
		if _, reached := s.LimitReached(context.Background()); reached || time.Since(began) != limitBound {
			t.Fatal(time.Since(began))
		}
	})
}
