package history

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	turnrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/turn"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// history records what reached the reader and answers with the configured page,
// result or error. The real reader, its authority and its retained records are
// exercised on the native graph in tests/engine/history_test.go.
type history struct {
	calls  int
	offset uint32
	key    domainhandoff.HistoryKey
	page   *handoff.HistoryListing
	result *domainconversation.Result
	err    error
}

func (s *history) List(_ context.Context, offset uint32) (*handoff.HistoryListing, error) {
	s.calls++
	s.offset = offset
	if s.err != nil {
		return nil, s.err
	}
	if s.page != nil {
		return s.page, nil
	}
	return &handoff.HistoryListing{Entries: []handoff.HistorySummary{}}, nil
}

func (s *history) Read(_ context.Context, key domainhandoff.HistoryKey) (*domainconversation.Result, error) {
	s.calls++
	s.key = key
	if s.err != nil {
		return nil, s.err
	}
	if s.result != nil {
		return s.result, nil
	}
	return nil, domainhandoff.Refused
}

// served are the methods over s, opened as boot does.
func served(t *testing.T, s History) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(s, Mapping{Binding: turnrpc.Binding, Evidence: turnrpc.Evidence}).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.HistoryServiceListProcedure, chatv1connect.HistoryServiceResultProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func call(t *testing.T, s *history, method, body, operation string) *envelope.Outcome {
	t.Helper()
	out, err := served(t, s)["chat.history."+method].Handle(context.Background(), envelope.Request{Body: json.RawMessage(body), OperationID: operation})
	if err != nil || out == nil {
		t.Fatal("history method failed", method, body, err)
	}
	return out
}

func bindingFixture(tag string) turn.TurnBinding {
	return turn.TurnBinding{ProfileID: "profile-" + tag, BackendGeneration: "generation-" + tag, OwnerID: "owner-" + tag, SessionID: "session-" + tag, TaskID: "task-" + tag, TaskEpoch: 9007199254740993, ParticipantID: "participant-" + tag, TurnID: "turn-" + tag, OperationID: "operation-" + tag, TurnGeneration: 18446744073709551615}
}

func TestMethodSetIsExactlyTheTwoReads(t *testing.T) {
	methods := served(t, &history{})
	names := make([]string, 0, len(methods))
	for name, method := range methods {
		names = append(names, name)
		if method.Concurrent || method.Handle == nil {
			t.Fatal("history method shape changed", name)
		}
	}
	slices.Sort(names)
	if !reflect.DeepEqual(names, []string{"chat.history.list", "chat.history.result"}) {
		t.Fatal("history method set changed", names)
	}
}

func TestACallerThatLeftDoesNotReachTheReader(t *testing.T) {
	s := &history{}
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, body := range map[string]string{"chat.history.list": `{"offset":0}`, "chat.history.result": requestKey} {
		out, err := served(t, s)[name].Handle(gone, envelope.Request{Body: []byte(body)})
		if out != nil || err == nil {
			t.Fatal(name, out, err)
		}
	}
	if s.calls != 0 {
		t.Fatal("a caller that left reached the reader", s.calls)
	}
}
