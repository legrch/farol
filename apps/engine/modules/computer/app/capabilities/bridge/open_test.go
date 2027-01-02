package bridge

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestEveryFailedOpenKeepsItsClass(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		break_ func(*starting, *capabilityport.StartSessionOpenParams)
		want   domain.OpenError
		// next is the code of the following open, empty where it is let through.
		next string
	}{
		"no publication": {func(p *starting, _ *capabilityport.StartSessionOpenParams) {
			p.publicationErr = errors.New("SECURE_MCP_WORKSPACE_REQUIRED")
		},
			domain.OpenError{Code: "SECURE_MCP_WORKSPACE_REQUIRED"}, ""},
		"a request of no shape": {func(_ *starting, r *capabilityport.StartSessionOpenParams) { r.IntentDigest = "short" },
			domain.OpenError{Code: codeInvalidOpen}, ""},
		"refused before publication": {func(p *starting, _ *capabilityport.StartSessionOpenParams) { p.ownerErr = errors.New("no owner") },
			domain.OpenError{Code: codeRefused}, ""},
		// A refusal of the publication itself leaves the slot behind: the desktop
		// cannot tell it from a lost one.
		"a refused publication": {func(p *starting, _ *capabilityport.StartSessionOpenParams) {
			p.publishErr = &domain.AuthorityFailure{Code: "COMPUTER_AUTHORITY_REFUSED"}
		}, domain.OpenError{
			Code:    "connector_open_unconfirmed",
			Unknown: true,
		}, codeBusy},
		"a lost publication": {func(p *starting, _ *capabilityport.StartSessionOpenParams) { p.publishErr = errors.New("lost") },
			domain.OpenError{
				Code:    "connector_open_unconfirmed",
				Unknown: true,
			}, codeBusy},
	} {
		s, p := started(t)
		request := startRequest("open", "first")
		test.break_(p, &request)
		if _, err := s.Open(ctx, request); openFailure(t, err) != test.want {
			t.Fatal(name, err)
		}
		if binding := s.Binding(); binding != nil {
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
		closure, err := s.Close(ctx, capabilityport.CloseOrder{})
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
		if _, err := s.Open(ctx, startRequest("open", "first")); openFailure(t, err) != (domain.OpenError{Code: test.code}) {
			t.Fatal(name, err)
		}
		if closure, err := s.Close(ctx, capabilityport.CloseOrder{Ended: connector.EndedByOwner}); err != nil || closure.Closed {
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
	for n := range openBurst {
		if _, err := s.Open(ctx, startRequest("open-"+strconv.Itoa(n), "run-"+strconv.Itoa(n))); err != nil {
			t.Fatal(n, err)
		}
		if _, err := s.Close(ctx, capabilityport.CloseOrder{}); err != nil {
			t.Fatal(n, err)
		}
	}
	if _, err := s.Open(ctx, startRequest("beyond", "beyond")); openFailure(t, err) != (domain.OpenError{Code: capabilityport.CodeStartLimit}) {
		t.Fatal(err)
	}
	if _, err := s.Close(ctx, capabilityport.CloseOrder{Ended: connector.EndedByOwner}); err != nil {
		t.Fatal("the owner's Stop", err)
	}
	p.now = p.now.Add(openWindow)
	if _, err := s.Open(ctx, startRequest("later", "later")); err != nil {
		t.Fatal("the window passed and the open is refused", err)
	}
}

func TestAnOpenWithoutItsLaunchContractIsUnknown(t *testing.T) {
	s, _ := started(t)
	s.Sessions = &startSessions{}
	if _, err := s.Open(context.Background(), startRequest("open", "first")); !openFailure(t, err).Unknown {
		t.Fatal(err)
	}
	if _, err := s.Close(context.Background(), capabilityport.CloseOrder{}); !errors.Is(err, errCloseUnconfirmed) {
		t.Fatal(err)
	}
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
		s.Publication = receipts(func(ctx context.Context, _ uint64) (identity.Publication, error) {
			return identity.Publication{}, unending(ctx)
		})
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

// Every field of an open reaches the session, a recovery's binding only where it
// is one, and an open of no shape does not reach it.
func TestAnOpenHandsTheSessionEveryField(t *testing.T) {
	ctx := context.Background()
	s, _ := started(t)
	from := identity.Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "before",
		ConnectorGeneration: "9007199254740993",
	}
	sessions := &startSessions{
		open: openedAs(from),
		onClose: func(acknowledge func(string) (string, error)) error {
			_, err := acknowledge("settled")
			return err
		},
	}
	s.Sessions = sessions
	publication, _ := s.Publication.Acknowledged(ctx, 3)
	request := startRequest("operation", "before")
	request.ConnectorGeneration = 9007199254740993
	root := "/profile/launch"
	want := connector.OpenCommand{
		OperationID:         "operation",
		Publication:         publication,
		RuntimeID:           "before",
		ConnectorGeneration: "9007199254740993",
		LaunchDigest:        request.IntentDigest,
		LifecycleRoot:       &root,
	}
	opened, err := s.Open(ctx, request)
	if err != nil || opened != (capabilityport.Opened{
		LaunchFile:   "/launch.json",
		LaunchSHA256: strings.Repeat("d", 64),
	}) {
		t.Fatal(opened, err)
	}
	if len(sessions.got) != 1 || !reflect.DeepEqual(sessions.got[0], want) {
		t.Fatalf("%+v", sessions.got)
	}
	if _, err := s.Close(ctx, capabilityport.CloseOrder{}); err != nil {
		t.Fatal(err)
	}
	request.RuntimeID = ""
	if _, err := s.Open(ctx, request); openFailure(t, err) != (domain.OpenError{Code: codeInvalidOpen}) || len(sessions.got) != 2 {
		t.Fatal("an invalid request reached the session", err, len(sessions.got))
	}
	request.RuntimeID, request.RecoveryFrom = "after", &from
	want.RuntimeID, want.RecoveryFrom = "after", &from
	if _, err := s.Open(ctx, request); err != nil || len(sessions.got) != 3 || !reflect.DeepEqual(sessions.got[2], want) {
		t.Fatalf("%v %+v", err, sessions.got)
	}
}

// The tests compose a real session under the bridge and repeat the two numbers
// of its open window.
const (
	openBurst  = 32
	openWindow = 10 * time.Minute
)
