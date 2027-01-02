package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestAStartOpensAndClosesTheRealSession(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	if binding := s.Binding(); binding != nil {
		t.Fatal("nothing was opened")
	}
	if last := s.Last(); last != (connector.Session{}) {
		t.Fatal("a session of no open", last)
	}
	opened, err := s.Open(ctx, startRequest("open", "first"))
	if err != nil || opened != (capabilityport.Opened{
		LaunchFile:   "/launch.json",
		LaunchSHA256: strings.Repeat("d", 64),
	}) {
		t.Fatal(opened, err)
	}
	want := identity.Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "first",
		ConnectorGeneration: "7",
	}
	if binding := s.Binding(); binding == nil || *binding != want {
		t.Fatal(binding)
	}
	if _, err := s.Open(ctx, startRequest("second", "second")); openFailure(t, err) != (domain.OpenError{Code: codeBusy}) || p.count("publish") != 1 {
		t.Fatal("a second open beside the first", err)
	}
	if last := s.Last(); last != (connector.Session{
		Binding: want,
		Open:    true,
	}) {
		t.Fatal(last)
	}
	closure, err := s.Close(ctx, capabilityport.CloseOrder{
		Ended:      connector.EndedByChange,
		ClientGone: true,
	})
	if last := s.Last(); last != (connector.Session{
		Binding: want,
		Ended:   connector.EndedByChange,
	}) {
		t.Fatal(last)
	}
	if err != nil || closure.OperationID != "close-x" || len(closure.Digest) != 64 {
		t.Fatal(closure, err)
	}
	closure.OperationID, closure.Digest = "", ""
	if closure != (connector.Closure{
		Closed:   true,
		Binding:  want,
		Recovery: "settled",
	}) {
		t.Fatal(closure)
	}
	// The order's proof that the client is gone reaches the endpoint.
	if got := p.log[1:]; !slices.Equal(got, []string{"session closed", "endpoint retired"}) {
		t.Fatal("one close", got)
	}
	if binding := s.Binding(); binding != nil {
		t.Fatal("the closed session is still named")
	}
	// Nothing open is no error, and nothing is asked.
	if again, err := s.Close(ctx, capabilityport.CloseOrder{}); err != nil || again != (connector.Closure{}) || p.count("session closed") != 1 {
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

// An open that may have published blocks every open and close until the owner's
// Stop reads that no participant of it is live. It asks neither of the two again,
// and revokes a participant which is still read once.
func TestTheOwnersStopIsTheWayOutOfAnUnknownOpenOrClose(t *testing.T) {
	ctx := context.Background()
	lost := errors.New("lost")
	owner := capabilityport.CloseOrder{Ended: connector.EndedByOwner}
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
			if _, err := s.Close(ctx, capabilityport.CloseOrder{}); err == nil {
				t.Fatal(name, "a lost close was told as closed")
			}
		} else if !openFailure(t, err).Unknown {
			t.Fatal(name, err)
		}
		// No other close lets go of it.
		if _, err := s.Close(ctx, capabilityport.CloseOrder{Ended: connector.EndedByLoss}); !errors.Is(err, errCloseUnconfirmed) {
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
		if binding := s.Binding(); binding != nil || s.Last() != (connector.Session{}) {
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
		if closure, err := s.Close(ctx, capabilityport.CloseOrder{}); err == nil || closure.Closed {
			t.Fatal("a close over a live handler", closure, err)
		}
		owner := capabilityport.CloseOrder{
			Ended:      connector.EndedByOwner,
			ClientGone: true,
		}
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
	if _, err := s.Close(ctx, capabilityport.CloseOrder{}); err != nil {
		t.Fatal(err)
	}
	p.live, p.withdrawErr = true, errors.New("lost")
	if _, err := s.Open(ctx, startRequest("next", "second")); openFailure(t, err).Unknown {
		t.Fatal("an open which published nothing", err)
	}
	if closure, err := s.Close(ctx, capabilityport.CloseOrder{Ended: connector.EndedByOwner}); err != nil || closure.Closed {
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

func TestAFailedCloseIsNeverAskedAgain(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	p.closeErr = errors.New("lost")
	if closure, err := s.Close(ctx, capabilityport.CloseOrder{}); err == nil || closure.Closed {
		t.Fatal(closure, err)
	}
	if binding := s.Binding(); binding == nil {
		t.Fatal("a session not known to be closed is forgotten")
	}
	if _, err := s.Close(ctx, capabilityport.CloseOrder{}); !errors.Is(err, errCloseUnconfirmed) || p.count("session closed") != 1 {
		t.Fatal("asked again", err, p.log)
	}
}

// The journal of an original stop is handed what the session acknowledged, and
// the session proves it: the digest is that of the reply's wire bytes, which is
// what the desktop digests.
func TestACloseUnderAnOriginalStopIsProvenByTheSession(t *testing.T) {
	ctx := context.Background()
	s, p := started(t)
	proofs := s.Sessions.(*sessioncap.Capability[struct{}])
	if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
		t.Fatal(err)
	}
	closure, err := s.Close(ctx, capabilityport.CloseOrder{OriginalStopParent: "parent"})
	if err != nil || !closure.Closed {
		t.Fatal(closure, err)
	}
	reply := `{"recovery":"settled","binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend",` +
		`"runtimeId":"first","connectorGeneration":"7"},"closed":true}`
	sum := sha256.Sum256([]byte(reply))
	if closure.Digest != hex.EncodeToString(sum[:]) {
		t.Fatal("another digest than the desktop's", closure.Digest)
	}
	if err := proofs.VerifyOriginalClose(ctx, capabilityport.OriginalClose{
		ParentID:          "parent",
		OperationID:       closure.OperationID,
		ReceiptDigest:     closure.Digest,
		BackendGeneration: closure.Binding.BackendGeneration,
		RuntimeID:         closure.Binding.RuntimeID,
	}); err != nil {
		t.Fatal("the session does not prove its own close", err)
	}
	if p.count("session closed") != 1 {
		t.Fatal(p.log)
	}
}

func TestAParentWithoutAnOpenSessionSendsNothing(t *testing.T) {
	ctx := context.Background()
	parent := capabilityport.CloseOrder{OriginalStopParent: "parent"}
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

func TestTheOrderOfACloseReachesTheSession(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		order      capabilityport.CloseOrder
		ordinary   bool
		ownerStops bool
		parent     string
	}{
		"any other":      {ordinary: true},
		"the owner's":    {order: capabilityport.CloseOrder{Ended: connector.EndedByOwner}, ownerStops: true},
		"under a parent": {order: capabilityport.CloseOrder{OriginalStopParent: "parent"}, ordinary: true, parent: "parent"},
	} {
		s, _ := started(t)
		asked := &closes{StartSessions: s.Sessions}
		s.Sessions = asked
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

func TestACloseHasABoundOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s, p := started(t)
		if _, err := s.Open(ctx, startRequest("open", "first")); err != nil {
			t.Fatal(err)
		}
		watched := &timed{StartSessions: s.Sessions}
		s.Sessions = watched
		closure, err := s.Close(ctx, capabilityport.CloseOrder{})
		if err != nil || !closure.Closed || p.count("session closed") != 1 {
			t.Fatal(closure, err, p.log)
		}
		if !slices.Equal(watched.left, []time.Duration{closeBound}) {
			t.Fatal(watched.left)
		}
	})
}

// A second close waits for the one under way, and then has nothing to close or
// nothing it may ask again.
func TestASecondCloseSendsNothing(t *testing.T) {
	for name, lost := range map[string]error{
		"confirmed": nil,
		"lost":      errors.New("lost"),
	} {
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

// A close records the backend's identity and ledger, says ordinary or the
// owner's by its order, and digests exactly the receipt it answers.
func TestACloseDigestsTheReceiptItAnswers(t *testing.T) {
	ctx := context.Background()
	binding := identity.Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: "9007199254740993",
	}
	for name, tc := range map[string]struct {
		order     capabilityport.CloseOrder
		ordinary  bool
		ownerStop bool
	}{
		"ordinary":      {ordinary: true},
		"owner stop":    {order: capabilityport.CloseOrder{Ended: connector.EndedByOwner}, ownerStop: true},
		"original stop": {order: capabilityport.CloseOrder{OriginalStopParent: "parent"}, ordinary: true},
	} {
		s, _ := started(t)
		var digest string
		sessions := &startSessions{
			open: openedAs(binding),
			onClose: func(acknowledge func(string) (string, error)) (err error) {
				digest, err = acknowledge("settled")
				return err
			},
		}
		s.Sessions = sessions
		if _, err := s.Open(ctx, startRequest("open", "runtime")); err != nil {
			t.Fatal(name, err)
		}
		closure, err := s.Close(ctx, tc.order)
		if err != nil {
			t.Fatal(name, err)
		}
		reply := `{"recovery":"settled","binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"closed":true}`
		sum := sha256.Sum256([]byte(reply))
		if want := (connector.Closure{
			Closed:      true,
			Binding:     binding,
			Recovery:    "settled",
			OperationID: "close-x",
			Digest:      hex.EncodeToString(sum[:]),
		}); closure != want || digest != want.Digest {
			t.Fatal(name, closure, digest)
		}
		got := sessions.got[1].(connector.CloseCommand)
		want := connector.CloseCommand{
			OperationID:        "close-x",
			Binding:            binding,
			OriginalStopParent: tc.order.OriginalStopParent,
			Ordinary:           tc.ordinary,
			OwnerStop:          tc.ownerStop,
			OwnerID:            "owner",
			ComputerID:         "computer",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s %+v", name, got)
		}
	}
}

// A refused close answers no receipt, even after it was acknowledged, and one of
// no shape never reaches the session. Either leaves its outcome to the owner's
// Stop.
func TestARefusedCloseAnswersNothing(t *testing.T) {
	ctx := context.Background()
	refused := errors.New("refused")
	for name, tc := range map[string]struct {
		parent string
		err    error
		asked  int
	}{
		"refused":  {err: refused, asked: 2},
		"no shape": {parent: "a parent", err: nil, asked: 1},
	} {
		s, _ := started(t)
		sessions := &startSessions{
			open: openedAs(identity.Binding{
				BuildID:             "build",
				ProfileID:           "profile",
				BackendGeneration:   "backend",
				RuntimeID:           "runtime",
				ConnectorGeneration: "7",
			}),
			onClose: func(acknowledge func(string) (string, error)) error {
				if _, err := acknowledge("settled"); err != nil {
					return err
				}
				return refused
			},
		}
		s.Sessions = sessions
		if _, err := s.Open(ctx, startRequest("open", "runtime")); err != nil {
			t.Fatal(name, err)
		}
		closure, err := s.Close(ctx, capabilityport.CloseOrder{OriginalStopParent: tc.parent})
		if tc.parent != "" {
			var unavailable *domain.WorkspaceFailure
			if !errors.As(err, &unavailable) || *unavailable != (domain.WorkspaceFailure{
				Code:   "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
				Source: "authority-store",
				Retry:  "never",
			}) {
				t.Fatal(name, err)
			}
		} else if !errors.Is(err, tc.err) {
			t.Fatal(name, err)
		}
		if closure != (connector.Closure{}) || len(sessions.got) != tc.asked {
			t.Fatal(name, closure, err, len(sessions.got))
		}
		if binding := s.Binding(); binding == nil || !s.blocked {
			t.Fatal(name, "the session is not known to be closed")
		}
	}
}

// closes records what each close asked of the sessions owner.
type closes struct {
	capabilityport.StartSessions
	commands []connector.CloseCommand
}

func (c *closes) Close(ctx context.Context, params capabilityport.StartSessionsCloseParams) (string, error) {
	command := params.Command
	acknowledge := params.Acknowledge

	c.commands = append(c.commands, command)
	return c.StartSessions.Close(ctx, capabilityport.StartSessionsCloseParams{
		Command:     command,
		Acknowledge: acknowledge,
	})
}

// timed records what was left of each close's own bound.
type timed struct {
	capabilityport.StartSessions
	left []time.Duration
}

func (s *timed) Close(ctx context.Context, params capabilityport.StartSessionsCloseParams) (string, error) {
	command := params.Command
	acknowledge := params.Acknowledge

	deadline, bounded := ctx.Deadline()
	if !bounded || ctx.Err() != nil {
		return "", errors.New("closed under no bound of its own")
	}
	s.left = append(s.left, time.Until(deadline))
	return s.StartSessions.Close(ctx, capabilityport.StartSessionsCloseParams{
		Command:     command,
		Acknowledge: acknowledge,
	})
}

type closing struct {
	closure connector.Closure
	err     error
}

func (s *Capability) closeAside() <-chan closing {
	done := make(chan closing, 1)
	go func() {
		closure, err := s.Close(context.Background(), capabilityport.CloseOrder{})
		done <- closing{closure, err}
	}()
	return done
}
