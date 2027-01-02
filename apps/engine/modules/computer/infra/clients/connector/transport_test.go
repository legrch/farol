package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// listening answers one address and records what else it is asked.
type listening struct {
	path    string
	token   string
	failure error
	asked   []string
}

func (l *listening) Address() (string, string) { return l.path, l.token }

func (l *listening) Close(context.Context) error {
	l.asked = append(l.asked, "close")
	return l.failure
}

func (l *listening) Retire() { l.asked = append(l.asked, "retire") }

func (l *listening) PublishLaunch(_ context.Context, data []byte) (string, string, error) {
	l.asked = append(l.asked, "publish "+string(data))
	return "file", "digest", l.failure
}

func TestTransportOfAStartedListenerIsTheEndpointOfItsBinding(t *testing.T) {
	binding := wire.ComputerConnectorBinding{
		BuildId:             "build",
		ProfileId:           "profile",
		BackendGeneration:   "backend",
		RuntimeId:           "runtime",
		ConnectorGeneration: "9007199254740993",
	}
	held := &listening{
		path:  "/fixture.sock",
		token: "token",
	}
	transport := transportOf(binding, held)
	want := connector.Endpoint{
		SocketPath: "/fixture.sock",
		Token:      "token",
		Binding: identity.Binding{
			BuildID:             "build",
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: "9007199254740993",
		},
	}
	if got := transport.Endpoint(); got != want {
		t.Fatal("endpoint", got)
	}
	if held.asked != nil {
		t.Fatal("the endpoint asked more than the address", held.asked)
	}
}

func TestTransportOfAFailedStartHasTheZeroEndpointAndTheListenersRefusals(t *testing.T) {
	refused := errors.New("refused")
	held := &listening{failure: refused}
	transport := transportOf(wire.ComputerConnectorBinding{
		BuildId:   "build",
		RuntimeId: "runtime",
	}, held)
	if got := transport.Endpoint(); got != (connector.Endpoint{}) {
		t.Fatal("endpoint of a failed start", got)
	}
	if err := transport.Close(t.Context()); err != refused {
		t.Fatal("close", err)
	}
	if launch, err := transport.PublishLaunch(t.Context(), []byte("{}")); err != refused || launch.File != "file" || launch.Digest != "digest" {
		t.Fatal("publish", err)
	}
	transport.Retire()
	if len(held.asked) != 3 || held.asked[0] != "close" || held.asked[1] != "publish {}" || held.asked[2] != "retire" {
		t.Fatal(held.asked)
	}
}

func TestTransportsAnswerTheListenerOfEachStartAlsoOfAFailedOne(t *testing.T) {
	binding := wire.ComputerConnectorBinding{RuntimeId: "runtime"}
	methods := []string{"one"}
	for _, failure := range []error{nil, errors.New("refused")} {
		held := &listening{}
		if failure == nil {
			held.path = "/fixture.sock"
		}
		dial := Transports(func(ctx context.Context, got wire.ComputerConnectorBinding, offered []string) (*listening, error) {
			if ctx != t.Context() || got != binding || len(offered) != 1 {
				t.Fatal("started another listener", got, offered)
			}
			return held, failure
		})
		transport, err := dial(t.Context(), binding, methods)
		if err != failure || transport == nil {
			t.Fatal("dial", transport, err)
		}
		if got := transport.Endpoint(); got.SocketPath != held.path || (failure == nil) != (got.Binding.RuntimeID == "runtime") {
			t.Fatal("endpoint", got)
		}
	}
}
