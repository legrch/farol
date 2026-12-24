package conversation

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	saved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/transport/desktop"
)

const (
	savedOperation = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11"
	savedAddress   = "https://chatgpt.com/c/12345678-abcd"
)

type shelf struct {
	record *conversation.Record
	answer repo.SavedConversationWrite
	err    error
}

func (s *shelf) Load(context.Context) (*conversation.Record, error) { return s.record, s.err }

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

func (s *shelf) Clear(context.Context) repo.SavedConversationWrite { return s.answer }

// idle is a ledger with no shared operation.
type idle struct{}

func (idle) Read(context.Context) (operation.Record, bool, error) {
	return operation.Record{}, false, nil
}
func (idle) Dismiss(context.Context) (string, error) { return "", nil }

type noon struct{}

func (noon) Now() time.Time                           { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) }
func (noon) After(time.Duration, func()) client.Alarm { return nil }

type quiet struct{}

func (quiet) Println(...any) {}

func savedMethods(t *testing.T, records *shelf) map[string]desktop.Method {
	t.Helper()
	service, err := saved.New(saved.Dependencies{Gate: new(sync.Mutex), Records: records, Shared: idle{}, Clock: noon{}, Log: quiet{}})
	if err != nil {
		t.Fatal(err)
	}
	return Saved(service)
}

func ask(t *testing.T, methods map[string]desktop.Method, name, body string) (status, code, data string) {
	t.Helper()
	outcome, err := methods["chat.conversation."+name].Handle(context.Background(), desktop.Request{OperationID: "effect", Body: json.RawMessage(body)})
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
			outcome, err := method.Handle(context.Background(), desktop.Request{OperationID: "effect", Body: json.RawMessage(body)})
			if err != nil || outcome.Status != "refused" {
				t.Error(name, body, outcome, err)
			}
		}
		unidentified, err := method.Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{}`)})
		if err != nil || unidentified.Status != "refused" {
			t.Error(name, unidentified, err)
		}
	}
}

func TestRecoverAnswersTheViewAndTheAddress(t *testing.T) {
	record := &conversation.Record{State: conversation.RecordRetained, OperationID: savedOperation, Address: savedAddress}
	status, code, data := ask(t, savedMethods(t, &shelf{record: record}), "recover", `{}`)
	if status != "ok" || code != "" || data != `{"view":"retained","continuity":"retained","address":"`+savedAddress+`"}` {
		t.Error(status, code, data)
	}
	if status, _, data := ask(t, savedMethods(t, &shelf{}), "recover", `{}`); status != "ok" || data != `{"view":"new","continuity":"not_observed"}` {
		t.Error(status, data)
	}
	fixture := &conversation.Record{State: conversation.RecordRetained, Address: "http://127.0.0.1:4173/chatgpt/c/12345678"}
	status, _, data = ask(t, savedMethods(t, &shelf{record: fixture}), "recover", `{"fixtureOrigin":"http://127.0.0.1:4173"}`)
	if status != "ok" || data != `{"view":"retained","continuity":"retained","address":"`+fixture.Address+`"}` {
		t.Error(status, data)
	}
	stuck := &shelf{err: repo.ErrSavedConversationCorrupt, answer: repo.SavedConversationRefused}
	status, code, _ = ask(t, savedMethods(t, stuck), "recover", `{}`)
	if status != "refused" || code != "CHATGPT_CONVERSATION_STATE_CORRUPT" {
		t.Error(status, code)
	}
	damaged := &shelf{err: repo.ErrSavedConversationCorrupt, answer: repo.SavedConversationWritten}
	status, _, data = ask(t, savedMethods(t, damaged), "recover", `{}`)
	if status != "ok" || data != `{"view":"new","continuity":"not_observed","setAside":true}` {
		t.Error(status, data)
	}
}
