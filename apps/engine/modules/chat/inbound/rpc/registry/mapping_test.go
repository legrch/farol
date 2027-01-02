package registry

import (
	"encoding/json"
	"strings"
	"testing"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAHalfSurrogateLeavesAsAReplacementAndNothingAbsentIsSent(t *testing.T) {
	message := state(registrysvc.State{
		Revision: 1,
		Tasks: []registrysvc.Task{{Live: conversation.Live{
			ID:        "t",
			SessionID: "t",
			TurnID:    "u",
			Label:     "cut \xed\xa0\xbd",
			Lifecycle: conversation.Idle,
			Agent:     conversation.AgentSummary{Presence: conversation.Cleared},
			Context:   conversation.ContextSummary{Presence: conversation.Cleared},
		}}},
	})
	task := message.Tasks[0]
	if task.Label != "cut \uFFFD" || task.Agent != nil || task.Context != nil || task.RequestedModel != nil {
		t.Fatal(task)
	}
}

// The answers of the methods, as the desktop reads them.
func TestEveryAnswerIsExact(t *testing.T) {
	const (
		first  = `"00000000-0000-4000-8000-`
		source = `{"epoch":"2","phase":"blocked","source":"retained_agent","code":"CODE"}`
	)
	h := serveWith(t, private(t), (&counted{}).New)
	h.exact("task.registry.open", `{}`, `{"revision":"0","tasks":[]}`)
	admitted := h.send("task.registry.admit", `{}`)
	id, turn := h.first()
	head := `"taskId":"` + id + `","sessionId":"` + h.read().Tasks[0].SessionId + `","turnId":"` + turn + `","label":"ChatGPT task 1","requestedModel":"Account default","requestedMode":"Account default","hasComputer":false,`
	if want := `{"revision":"1","task":{` + head + `"pinned":false,"lifecycle":"idle"}}`; string(admitted.Data) != want || !strings.HasPrefix(`"`+id, first) {
		t.Fatal(string(admitted.Data), "want", want)
	}
	h.exact("task.registry.steps", `{"command":"activate","task":"`+id+`"}`, `{"steps":[]}`)
	h.exact("task.registry.steps", `{"command":"close","task":"`+id+`","writable":true}`, `{"steps":["remove","context","route"]}`)
	h.exact("task.registry.edit", h.of(`{"taskId":"t","pinned":true}`), `{"revision":"2","task":{`+head+`"pinned":true,"lifecycle":"idle"}}`)
	h.exact("task.registry.observe", h.of(`{"taskId":"t","activity":"running"}`), `{"revision":"3","task":{`+head+`"pinned":true,"lifecycle":"running"}}`)
	h.exact("task.registry.observe", h.of(`{"taskId":"t","context":{"summary":`+source+`}}`),
		`{"revision":"4","task":{`+head+`"pinned":true,"lifecycle":"running","context":`+source+`}}`)
	whole := head + `"pinned":true,"lifecycle":"running","context":` + source + `,"conversationUrl":"https://chatgpt.com/c/1"}`
	h.exact("task.registry.observe", h.of(`{"taskId":"t","conversation":{"url":"https://chatgpt.com/c/1"}}`), `{"revision":"4","task":{`+whole+`}`)
	h.exact("task.registry.read", `{}`, `{"revision":"4","tasks":[{`+whole+`]}`)
	ticket := h.send("task.registry.cancel", h.of(`{"taskId":"t"}`))
	var issued wire.TaskRegistryTicket
	if err := json.Unmarshal(ticket.Data, &issued); err != nil || string(ticket.Data) != `{"revision":"4","ticket":"`+issued.Ticket+`"}` {
		t.Fatal(string(ticket.Data), err)
	}
	h.exact("task.registry.cancelled", `{"ticket":"`+issued.Ticket+`","result":"cancelled"}`,
		`{"revision":"5","task":{`+strings.Replace(whole, `"lifecycle":"running"`, `"lifecycle":"cancelled"`, 1)+`}`)
	h.exact("task.registry.observe", h.of(`{"taskId":"t","context":{}}`), `{"revision":"6","task":{`+
		head+`"pinned":true,"lifecycle":"cancelled","conversationUrl":"https://chatgpt.com/c/1"}}`)
	h.exact("task.registry.close", h.of(`{"taskId":"t"}`), `{"revision":"7"}`)
	h.exact("task.registry.drain", `{}`, `{"revision":"7"}`)
}
