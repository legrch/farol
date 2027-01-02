package conversation

import (
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestRecoverAnswersTheViewAndTheAddress(t *testing.T) {
	record := &conversation.Record{
		State:       conversation.RecordRetained,
		OperationID: savedOperation,
		Address:     savedAddress,
	}
	status, code, data := ask(t, savedMethods(t, &shelf{record: record}), "recover", `{}`)
	if status != "ok" || code != "" || data != `{"view":"retained","continuity":"retained","address":"`+savedAddress+`"}` {
		t.Error(status, code, data)
	}
	if status, _, data := ask(t, savedMethods(t, &shelf{}), "recover", `{}`); status != "ok" || data != `{"view":"new","continuity":"not_observed"}` {
		t.Error(status, data)
	}
	fixture := &conversation.Record{
		State:   conversation.RecordRetained,
		Address: "http://127.0.0.1:4173/chatgpt/c/12345678",
	}
	status, _, data = ask(t, savedMethods(t, &shelf{record: fixture}), "recover", `{"fixtureOrigin":"http://127.0.0.1:4173"}`)
	if status != "ok" || data != `{"view":"retained","continuity":"retained","address":"`+fixture.Address+`"}` {
		t.Error(status, data)
	}
	stuck := &shelf{
		err:    repoport.ErrSavedConversationCorrupt,
		answer: repoport.SavedConversationRefused,
	}
	status, code, _ = ask(t, savedMethods(t, stuck), "recover", `{}`)
	if status != "refused" || code != "CHATGPT_CONVERSATION_STATE_CORRUPT" {
		t.Error(status, code)
	}
	damaged := &shelf{
		err:    repoport.ErrSavedConversationCorrupt,
		answer: repoport.SavedConversationWritten,
	}
	status, _, data = ask(t, savedMethods(t, damaged), "recover", `{}`)
	if status != "ok" || data != `{"view":"new","continuity":"not_observed","setAside":true}` {
		t.Error(status, data)
	}
}
