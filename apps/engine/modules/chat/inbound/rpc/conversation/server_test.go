package conversation

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/retained"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	conversationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

const (
	savedOperation = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11"
	savedAddress   = "https://chatgpt.com/c/12345678-abcd"
)

type shelf struct {
	pending, review bool
	record          *conversation.Record
	answer          repo.SavedConversationWrite
	err             error
	// reached counts the reads and the removals.
	reached int
}

func (s *shelf) Load(context.Context) (*conversation.Record, error) {
	s.reached++
	return s.record, s.err
}

func (s *shelf) SetAside(context.Context) repo.SavedConversationWrite {
	s.record, s.err = nil, nil
	return s.answer
}

func (s *shelf) Untold(context.Context) (bool, error) { return false, nil }

func (s *shelf) Told(context.Context) repo.SavedConversationWrite { return s.answer }

func (s *shelf) Save(_ context.Context, record conversation.Record) repo.SavedConversationWrite {
	s.record = &record
	return s.answer
}

func (s *shelf) Clear(context.Context) repo.SavedConversationWrite {
	s.reached++
	return s.answer
}

// The shelf is also the read-only task's slot: pending holds a preview in it.
func (s *shelf) Take() (*capability.Preview, error) {
	if s.pending {
		return &capability.Preview{}, nil
	}
	return nil, nil
}

func (s *shelf) Release(*capability.Preview) {}

// idle is a ledger with no shared operation.
type idle struct{}

func (s *shelf) Observe(context.Context) (bool, <-chan struct{}, error) {
	return s.review, make(chan struct{}), nil
}

func (idle) Read(context.Context) (operation.Record, bool, error) {
	return operation.Record{}, false, nil
}
func (idle) Dismiss(context.Context) (operation.Record, string, error) {
	return operation.Record{}, "", nil
}

type noon struct{}

func (noon) Now() time.Time                           { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) }
func (noon) After(time.Duration, func()) client.Alarm { return nil }

type quiet struct{}

func (quiet) Println(...any) {}

func savedMethods(t *testing.T, records *shelf) map[string]envelope.Method {
	t.Helper()
	record, err := retained.New(retained.Dependencies{
		Previews: records,
		Settings: records, Gate: new(sync.Mutex), Records: records, Shared: idle{}, Clock: noon{}, Log: quiet{}})
	if err != nil {
		t.Fatal(err)
	}
	service, err := conversationsvc.New(conversationsvc.Dependencies{Saved: record})
	if err != nil {
		t.Fatal(err)
	}
	server := connect.NewServer()
	New(service).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.ConversationServiceRecoverProcedure, chatv1connect.ConversationServiceRemoveProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func ask(t *testing.T, methods map[string]envelope.Method, name, body string) (status, code, data string) {
	t.Helper()
	outcome, err := methods["chat.conversation."+name].Handle(context.Background(), envelope.Request{OperationID: "effect", Body: json.RawMessage(body)})
	if err != nil {
		t.Fatal(name, body, err)
	}
	return outcome.Status, outcome.Code, string(outcome.Data)
}

// Where the record is kept is the launch's: no request can name it, and none is
// concurrent.
func TestSavedNamesNoPlace(t *testing.T) {
	methods := savedMethods(t, &shelf{})
	if len(methods) != 2 {
		t.Fatal(len(methods))
	}
	for name, method := range methods {
		if method.Concurrent {
			t.Error(name, "is concurrent")
		}
		for _, body := range []string{`{"state":"/tmp/other"}`, `{"directory":"/tmp/other"}`, `[]`, ``} {
			outcome, err := method.Handle(context.Background(), envelope.Request{OperationID: "effect", Body: json.RawMessage(body)})
			if err != nil || outcome.Status != "refused" {
				t.Error(name, body, outcome, err)
			}
		}
		unidentified, err := method.Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{}`)})
		if err != nil || unidentified.Status != "refused" {
			t.Error(name, unidentified, err)
		}
	}
}

// A caller that left does not reach the record.
func TestACallerThatLeftWritesNothing(t *testing.T) {
	record := &conversation.Record{State: conversation.RecordRetained, OperationID: savedOperation, Address: savedAddress}
	records := &shelf{record: record, answer: repo.SavedConversationWritten}
	methods := savedMethods(t, records)
	ctx, leave := context.WithCancel(t.Context())
	leave()
	for _, name := range []string{"recover", "remove"} {
		out, err := methods["chat.conversation."+name].Handle(ctx, envelope.Request{OperationID: "effect", Body: json.RawMessage(`{}`)})
		if err != nil || out.Status != "refused" || out.Code != "CHATGPT_CONVERSATION_STATE_FAILED" || records.reached != 0 {
			t.Error(name, out, err, records.reached)
		}
		if status, code, _ := ask(t, methods, name, `{}`); status != "ok" || records.reached == 0 {
			t.Error(name, status, code)
		}
		records.reached = 0
	}
}
