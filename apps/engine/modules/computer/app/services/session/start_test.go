package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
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

func (p *starting) Claim(string) error { return nil }

func (p *starting) DetachRenewal(struct{}) {}

func (p *starting) WithdrawConnector(context.Context, string) error {
	p.did("revoked")
	if p.withdrawErr == nil {
		p.live = false
	}
	return p.withdrawErr
}

func (p *starting) StopRestricted(context.Context) (bool, error) { return false, nil }

func (p *starting) SettingsCurrent(context.Context, connectorwire.Publication) error {
	return p.settingsErr
}

func (p *starting) RefreshApproval(context.Context) error { return p.refreshErr }

func (p *starting) WithApproval(_ context.Context, _ connectorwire.Publication, inspect func(*authority.Approval) error) error {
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

func (p *starting) Ledger() repo.ConnectorLedger { return settledLedger{} }

func (p *starting) NewID() (string, error) { return "participant", nil }

func (p *starting) ValidLifecycleRoot(string) bool { return true }

func (p *starting) ValidEndpoint(connector.Endpoint) bool { return true }

func (p *starting) ValidOpened(connector.Opened) bool { return true }

func (p *starting) EncodeLaunch(connector.Opened, string, string) ([]byte, error) {
	return []byte("launch"), nil
}

func (p *starting) Guard(connector.Host, connectorwire.Publication, uint64) (struct{}, capability.ConnectorRevocation) {
	return struct{}{}, p
}

func (p *starting) Owner(struct{}, repo.ConnectorLaunch) (capability.ConnectorParticipant, error) {
	return p, p.ownerErr
}

func (p *starting) Route(struct{}, *Slot[struct{}], connector.ExecutionCeiling) (*connector.CodexRead, error) {
	return nil, nil
}

func (p *starting) Start(_ context.Context, _ struct{}, binding connectorwire.Binding) (client.ConnectorTransport, error) {
	return &startingTransport{p: p, binding: binding}, nil
}

func (p *starting) AttachRenewal(struct{}) {}

func (p *starting) Renew(context.Context, struct{}) error { return nil }

func (p *starting) Publish(context.Context) error { p.did("publish"); return p.publishErr }

func (p *starting) Resume(context.Context) error { p.did("publish"); return p.publishErr }

func (p *starting) Reconnect(context.Context) (*authority.Binding, error) { return nil, nil }

func (p *starting) ExecutionCeiling(context.Context) (*connector.ExecutionCeiling, error) {
	return &connector.ExecutionCeiling{}, nil
}

func (p *starting) Withdraw(ctx context.Context) error { return ctx.Err() }

func (p *starting) WithdrawOriginalStop(context.Context, string) error { return nil }

func (p *starting) ValidateOriginalStopConnector(context.Context, string, string, string, string, string) error {
	return nil
}

func (p *starting) Release(context.Context) error { return nil }

func (p *starting) ConfirmOwnerStop(context.Context) error { return nil }

// Close is the slot guard's.
func (p *starting) Close() {}

type settledLedger struct{}

func (settledLedger) RecoveryDisposition(context.Context, bool) (ledger.Disposition, error) {
	return ledger.SettledLedger, nil
}

func (settledLedger) ReserveRecovery(context.Context) (bool, error) { return true, nil }

func (settledLedger) ReleaseRecovery() {}

type startingTransport struct {
	p       *starting
	binding connectorwire.Binding
	// asked: the one close was asked, and every later call observes it.
	asked bool
}

func (t *startingTransport) Endpoint() connector.Endpoint {
	return connector.Endpoint{Binding: t.binding, SocketPath: "/open.sock", Token: strings.Repeat("A", 43)}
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

// repliedDigest digests a receipt as the desktop's wire spells it.
type repliedDigest struct{}

func (repliedDigest) CloseDigest(r connector.CloseReceipt) (string, error) {
	b := r.Binding
	sum := sha256.Sum256([]byte(`{"recovery":"` + r.Recovery + `","binding":{"buildId":"` + b.BuildID + `","profileId":"` + b.ProfileID +
		`","backendGeneration":"` + b.BackendGeneration + `","runtimeId":"` + b.RuntimeID +
		`","connectorGeneration":"` + b.ConnectorGeneration + `"},"closed":true}`))
	return hex.EncodeToString(sum[:]), nil
}

// started is the adapter over a real session service.
func started(t *testing.T) (*Starts, *starting) {
	t.Helper()
	p := &starting{now: time.Unix(1900000000, 0)}
	lifetime, cancel := context.WithCancel(context.Background())
	var clock port.Clock = p
	service, err := New(Dependencies[struct{}]{Lifetime: lifetime, Cancel: cancel, Admission: fake.NewAdmission(),
		Clock: clock, Timers: &fake.Timers{}, Root: p, OriginalStop: p, Restriction: p, Unavailable: func() error { return errors.New("unavailable") },
		Settings: p, Gate: p, Home: p, IDs: p, Codec: p, Parts: p, Journal: p, Observer: p, Digests: &digesterDouble{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = service.Shutdown(context.Background(), ShutdownCommand{})
	})
	closes := 0
	return &Starts{Sessions: service, Home: p, LifecycleRoot: "/profile/launch",
		Publication: func(_ context.Context, generation uint64) (connectorwire.Publication, error) {
			if generation != 3 {
				t.Error("the publication of another generation", generation)
			}
			return connectorwire.Publication{Fence: "9", StoreRevision: "4", SettingsRevision: "8", Generation: "3",
				ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publication"}, p.publicationErr
		},
		NewID:   func() string { closes++; return "close-" + strings.Repeat("x", closes) },
		Digests: repliedDigest{}, Unavailable: func() error { return errUnavailable }, WithTimeout: context.WithTimeout,
		Closes: &sync.Mutex{}, State: &sync.Mutex{},
	}, p
}

// startSessions records the last command of each operation and answers with err.
type startSessions struct {
	err  error
	got  []any
	open *OpenResult
	// onClose runs inside Close, before it answers.
	onClose func(CloseCommand) error
	// limit answers OpenLimit where a test has something to say of it.
	limit func(context.Context) (*OpenLimitResult, error)
}

func (s *startSessions) Open(_ context.Context, cmd OpenCommand) (*OpenResult, error) {
	s.got = append(s.got, cmd)
	if s.err != nil {
		return nil, s.err
	}
	return s.open, nil
}

func (s *startSessions) OpenLimit(ctx context.Context, _ OpenLimitQuery) (*OpenLimitResult, error) {
	if s.limit != nil {
		return s.limit(ctx)
	}
	return &OpenLimitResult{}, nil
}

func (s *startSessions) Settle(_ context.Context, cmd SettleCommand) (*SettleResult, error) {
	s.got = append(s.got, cmd)
	if s.err != nil {
		return nil, s.err
	}
	return &SettleResult{}, nil
}

func (s *startSessions) Close(_ context.Context, cmd CloseCommand) (*CloseResult, error) {
	s.got = append(s.got, cmd)
	if s.onClose != nil {
		if err := s.onClose(cmd); err != nil {
			return nil, err
		}
	}
	if s.err != nil {
		return nil, s.err
	}
	return &CloseResult{}, nil
}

func startRequest(operation, runtime string) capability.OpenRequest {
	return capability.OpenRequest{RequestID: "request-" + operation, OperationID: operation, RuntimeID: runtime, ComputerGeneration: 3,
		ConnectorGeneration: 7, IntentDigest: strings.Repeat("b", 64), ChallengeSHA256: strings.Repeat("c", 64)}
}

// openFailure is the open's end as the start reads it.
func openFailure(t *testing.T, err error) connector.OpenError {
	t.Helper()
	var failed *connector.OpenError
	if !errors.As(err, &failed) {
		t.Fatal("not an open's end", err)
	}
	return *failed
}

func TestEveryFailedOpenKeepsItsClass(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		break_ func(*starting, *capability.OpenRequest)
		want   connector.OpenError
		// next is the code of the following open, empty where it is let through.
		next string
	}{
		"no publication": {func(p *starting, _ *capability.OpenRequest) {
			p.publicationErr = errors.New("SECURE_MCP_WORKSPACE_REQUIRED")
		},
			connector.OpenError{Code: "SECURE_MCP_WORKSPACE_REQUIRED"}, ""},
		"a request of no shape": {func(_ *starting, r *capability.OpenRequest) { r.IntentDigest = "short" },
			connector.OpenError{Code: codeInvalidOpen}, ""},
		"refused before publication": {func(p *starting, _ *capability.OpenRequest) { p.ownerErr = errors.New("no owner") },
			connector.OpenError{Code: codeRefused}, ""},
		// A refusal of the publication itself leaves the slot behind: the desktop
		// cannot tell it from a lost one.
		"a refused publication": {func(p *starting, _ *capability.OpenRequest) {
			p.publishErr = &authority.Failure{Code: "COMPUTER_AUTHORITY_REFUSED"}
		}, connector.OpenError{Code: "connector_open_unconfirmed", Unknown: true}, codeBusy},
		"a lost publication": {func(p *starting, _ *capability.OpenRequest) { p.publishErr = errors.New("lost") },
			connector.OpenError{Code: "connector_open_unconfirmed", Unknown: true}, codeBusy},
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
		case test.next != "" && (openFailure(t, err) != (connector.OpenError{Code: test.next}) || p.count("publish") != published):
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

func (c coded) Code() string { return string(c) }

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
		if _, err := s.Open(ctx, startRequest("open", "first")); openFailure(t, err) != (connector.OpenError{Code: test.code}) {
			t.Fatal(name, err)
		}
		if closure, err := s.Close(ctx, capability.CloseOrder{Ended: connector.EndedByOwner}); err != nil || closure.Closed {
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
	for n := range OpenBurst {
		if _, err := s.Open(ctx, startRequest("open-"+strconv.Itoa(n), "run-"+strconv.Itoa(n))); err != nil {
			t.Fatal(n, err)
		}
		if _, err := s.Close(ctx, capability.CloseOrder{}); err != nil {
			t.Fatal(n, err)
		}
	}
	if _, err := s.Open(ctx, startRequest("beyond", "beyond")); openFailure(t, err) != (connector.OpenError{Code: capability.CodeStartLimit}) {
		t.Fatal(err)
	}
	if _, err := s.Close(ctx, capability.CloseOrder{Ended: connector.EndedByOwner}); err != nil {
		t.Fatal("the owner's Stop", err)
	}
	p.now = p.now.Add(OpenWindow)
	if _, err := s.Open(ctx, startRequest("later", "later")); err != nil {
		t.Fatal("the window passed and the open is refused", err)
	}
}

func TestAnOpenWithoutItsLaunchContractIsUnknown(t *testing.T) {
	s, _ := started(t)
	s.Sessions = &startSessions{open: &OpenResult{}}
	if _, err := s.Open(context.Background(), startRequest("open", "first")); !openFailure(t, err).Unknown {
		t.Fatal(err)
	}
	if _, err := s.Close(context.Background(), capability.CloseOrder{}); !errors.Is(err, errCloseUnconfirmed) {
		t.Fatal(err)
	}
}

// closes records what each close asked of the sessions owner.
type closes struct {
	StartSessions
	commands []CloseCommand
}

func (c *closes) Close(ctx context.Context, command CloseCommand) (*CloseResult, error) {
	c.commands = append(c.commands, command)
	return c.StartSessions.Close(ctx, command)
}

// timed records what was left of each close's own bound.
type timed struct {
	StartSessions
	left []time.Duration
}

func (s *timed) Close(ctx context.Context, command CloseCommand) (*CloseResult, error) {
	deadline, bounded := ctx.Deadline()
	if !bounded || ctx.Err() != nil {
		return nil, errors.New("closed under no bound of its own")
	}
	s.left = append(s.left, time.Until(deadline))
	return s.StartSessions.Close(ctx, command)
}

// unending waits for its context to end, as a chat or a publication which does
// not answer.
func unending(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestAPublicationThatDoesNotAnswerSendsNoOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s, p := started(t)
		published := s.Publication
		s.Publication = func(ctx context.Context, _ uint64) (connectorwire.Publication, error) {
			return connectorwire.Publication{}, unending(ctx)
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

// heldSessions is a sessions owner whose answers wait for the test. asked names each
// call that reached it.
type heldSessions struct {
	StartSessions
	asked         chan string
	answer        chan error
	opens, closes atomic.Int32
}

func (h *heldSessions) Open(_ context.Context, command OpenCommand) (*OpenResult, error) {
	h.opens.Add(1)
	h.asked <- "open"
	if err := <-h.answer; err != nil {
		return nil, err
	}
	file, digest := "/launch.json", strings.Repeat("d", 64)
	return &OpenResult{Opened: connector.Opened{LaunchFile: &file, LaunchSHA256: &digest,
		Endpoint: connector.Endpoint{SocketPath: "/open.sock", Token: strings.Repeat("A", 43), Binding: connectorwire.Binding{
			BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: command.RuntimeID,
			ConnectorGeneration: command.ConnectorGeneration}}}}, nil
}

func (h *heldSessions) Close(_ context.Context, command CloseCommand) (*CloseResult, error) {
	h.closes.Add(1)
	h.asked <- "close"
	if err := <-h.answer; err != nil {
		return nil, err
	}
	_, err := command.Acknowledge("settled")
	return &CloseResult{Recovery: "settled"}, err
}

// holding is the adapter over a sessions owner that answers when told to.
func holding(t *testing.T) (*Starts, *heldSessions) {
	t.Helper()
	s, _ := started(t)
	owner := &heldSessions{StartSessions: s.Sessions, asked: make(chan string, 8), answer: make(chan error)}
	s.Sessions = owner
	return s, owner
}

type closing struct {
	closure connector.Closure
	err     error
}

func (s *Starts) closeAside() <-chan closing {
	done := make(chan closing, 1)
	go func() {
		closure, err := s.Close(context.Background(), capability.CloseOrder{})
		done <- closing{closure, err}
	}()
	return done
}

func (s *Starts) openAside(request capability.OpenRequest) <-chan error {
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

func TestNothingIsSentBesideAnOpenUnderWay(t *testing.T) {
	s, owner := holding(t)
	first := s.openAside(startRequest("open", "first"))
	<-owner.asked
	err := unasked(t, owner, s.openAside(startRequest("second", "second")))
	if openFailure(t, err) != (connector.OpenError{Code: codeBusy}) {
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

// The limit question waits behind the session's work for limitBound at most: a
// start that has no answer goes on to the Open, which decides.
func TestTheLimitQuestionIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sessions := &startSessions{limit: func(ctx context.Context) (*OpenLimitResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		s := &Starts{Sessions: sessions, WithTimeout: context.WithTimeout}
		began := time.Now()
		if _, reached := s.LimitReached(context.Background()); reached || time.Since(began) != limitBound {
			t.Fatal(time.Since(began))
		}
	})
}

// openedAs is a slot opened under a binding, with its launch contract.
func openedAs(binding connectorwire.Binding) *OpenResult {
	file, digest := "/launch.json", strings.Repeat("d", 64)
	return &OpenResult{Opened: connector.Opened{LaunchFile: &file, LaunchSHA256: &digest,
		Endpoint: connector.Endpoint{SocketPath: "/open.sock", Token: strings.Repeat("A", 43), Binding: binding}}}
}

// Every field of an open reaches the session, a recovery's binding only where it
// is one, and an open of no shape does not reach it.
func TestAnOpenHandsTheSessionEveryField(t *testing.T) {
	ctx := context.Background()
	s, _ := started(t)
	from := connectorwire.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "before", ConnectorGeneration: "9007199254740993"}
	sessions := &startSessions{open: openedAs(from), onClose: func(cmd CloseCommand) error {
		_, err := cmd.Acknowledge("settled")
		return err
	}}
	s.Sessions = sessions
	publication, _ := s.Publication(ctx, 3)
	request := startRequest("operation", "before")
	request.ConnectorGeneration = 9007199254740993
	challenge, root := request.ChallengeSHA256, "/profile/launch"
	want := OpenCommand{OperationID: "operation", Publication: publication, RuntimeID: "before", ConnectorGeneration: "9007199254740993",
		LaunchDigest: request.IntentDigest, Challenge: &challenge, LifecycleRoot: &root}
	opened, err := s.Open(ctx, request)
	if err != nil || opened != (capability.Opened{LaunchFile: "/launch.json", LaunchSHA256: strings.Repeat("d", 64)}) {
		t.Fatal(opened, err)
	}
	if len(sessions.got) != 1 || !reflect.DeepEqual(sessions.got[0], want) {
		t.Fatalf("%+v", sessions.got)
	}
	if _, err := s.Close(ctx, capability.CloseOrder{}); err != nil {
		t.Fatal(err)
	}
	request.RuntimeID = ""
	if _, err := s.Open(ctx, request); openFailure(t, err) != (connector.OpenError{Code: codeInvalidOpen}) || len(sessions.got) != 2 {
		t.Fatal("an invalid request reached the session", err, len(sessions.got))
	}
	request.RuntimeID, request.RecoveryFrom = "after", &from
	want.RuntimeID, want.RecoveryFrom = "after", &from
	if _, err := s.Open(ctx, request); err != nil || len(sessions.got) != 3 || !reflect.DeepEqual(sessions.got[2], want) {
		t.Fatalf("%v %+v", err, sessions.got)
	}
}

// limits are values at and beside every limit of the wire.
var limits = []string{"", "a", "0", "01", "7", "-1", "9007199254740991", "9007199254740992", "9007199254740993", "18446744073709551615",
	"18446744073709551616", "99999999999999999999", strings.Repeat("a", 63), strings.Repeat("a", 64), strings.Repeat("A", 64), strings.Repeat("a", 65),
	strings.Repeat("a", 128), strings.Repeat("a", 129), strings.Repeat("b", 256), strings.Repeat("b", 257), "-a", "a b", "a/b:c.d_e-f", "a\n", "a\x00", "\xff", "ж"}

// A command is refused before the session exactly where the desktop's wire
// refuses it.
func TestACommandHasTheShapeOfItsWire(t *testing.T) {
	challenge, root, parent := strings.Repeat("c", 64), "/profile/launch", "parent"
	from := connectorwire.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "before", ConnectorGeneration: "7"}
	open := OpenCommand{Publication: connectorwire.Publication{Fence: "9", StoreRevision: "4", SettingsRevision: "8", Generation: "3",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publication"}, RuntimeID: "runtime", ConnectorGeneration: "7",
		LaunchDigest: strings.Repeat("b", 64)}
	bindingOf := func(b connectorwire.Binding) wire.ComputerConnectorBinding {
		return wire.ComputerConnectorBinding{BuildId: b.BuildID, ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration,
			RuntimeId: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}
	}
	accepted := 0
	compare := func(name string) {
		t.Helper()
		p := open.Publication
		request := wire.ComputerConnectorOpen{Publication: wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision,
			SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID},
			RuntimeId: open.RuntimeID, ConnectorGeneration: open.ConnectorGeneration, LaunchDigest: open.LaunchDigest,
			ChallengeSha256: open.Challenge, LifecycleRoot: open.LifecycleRoot}
		if open.RecoveryFrom != nil {
			binding := bindingOf(*open.RecoveryFrom)
			request.RecoveryFrom = &binding
		}
		want := envelope.ValidateValue("ComputerConnectorOpen", request) == nil
		if got := open.shaped(); got != want {
			t.Errorf("open, %s: %v, the wire says %v", name, got, want)
		}
		closing, reply := CloseCommand{Binding: from, OriginalStopParent: parent}, wire.ComputerConnectorClose{Binding: bindingOf(from)}
		if parent != "" {
			reply.OriginalStopParent = &parent
		}
		if got, closes := closing.shaped(), envelope.ValidateValue("ComputerConnectorClose", reply) == nil; got != closes {
			t.Errorf("close, %s: %v, the wire says %v", name, got, closes)
		}
		if want {
			accepted++
		}
	}
	// Absent members first, then each of them present, then every member at every
	// limit. An empty root passes the shape.
	compare("nothing optional")
	open.LifecycleRoot = &root
	compare("a root without a challenge")
	open.Challenge, open.RecoveryFrom = &challenge, &from
	compare("everything")
	if accepted != 3 {
		t.Fatal("the fixture has no shape", accepted)
	}
	for i, member := range []*string{&open.Publication.Fence, &open.Publication.StoreRevision, &open.Publication.SettingsRevision,
		&open.Publication.Generation, &open.Publication.ApprovalDigest, &open.Publication.PublishOperationID, &open.RuntimeID,
		&open.ConnectorGeneration, &open.LaunchDigest, &challenge, &root, &from.BuildID, &from.ProfileID, &from.BackendGeneration,
		&from.RuntimeID, &from.ConnectorGeneration, &parent} {
		good := *member
		for _, value := range limits {
			*member = value
			compare(strconv.Itoa(i) + " " + strconv.Quote(value))
		}
		*member = good
	}
}
