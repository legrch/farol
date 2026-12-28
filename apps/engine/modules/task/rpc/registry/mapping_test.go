package registry

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAHalfSurrogateLeavesAsAReplacementAndNothingAbsentIsSent(t *testing.T) {
	message := state(owner.State{Revision: 1, Tasks: []owner.Task{{Live: registry.Live{
		ID: "t", SessionID: "t", TurnID: "u", Label: "cut \xed\xa0\xbd", Lifecycle: registry.Idle,
		Agent:   registry.AgentSummary{Presence: registry.Cleared},
		Context: registry.ContextSummary{Presence: registry.Cleared},
	}}}})
	// A message holds only valid text.
	if !utf8.ValidString(message.Tasks[0].Label) {
		t.Fatal(message.Tasks[0].Label)
	}
	answer, err := stated[wire.Empty]("Empty").Result(message)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(answer)
	if err != nil || wire.Validate("TaskRegistryState", data) != nil {
		t.Fatal(string(data), err)
	}
	var got wire.TaskRegistryState
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Tasks[0].Label != "cut \uFFFD" || strings.Contains(string(data), "agent") ||
		strings.Contains(string(data), "context") || strings.Contains(string(data), "requestedModel") {
		t.Fatal(string(data))
	}
}

// The answers of the methods, as the desktop reads them.
func TestEveryAnswerIsExact(t *testing.T) {
	const (
		first  = `"00000000-0000-4000-8000-`
		agent  = `{"phase":"running","workspaceId":"w","parentDelivery":"pending","workspaceEnforcement":"verified","resultAvailable":false}`
		shown  = `{"assignmentBindingSha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","phase":"completed","workspaceId":"w","parentDelivery":"acknowledged","workspaceEnforcement":"verified","resultAvailable":true,"observation":"current"}`
		source = `{"epoch":"2","phase":"blocked","source":"retained_agent","code":"CODE"}`
	)
	h := serveWith(t, private(t), &counted{})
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
	h.exact("task.registry.observe", h.of(`{"taskId":"t","agent":{"summary":`+agent+`}}`),
		`{"revision":"4","task":{`+head+`"pinned":true,"lifecycle":"running","agent":`+agent+`}}`)
	h.exact("task.registry.observe", h.of(`{"taskId":"t","agent":{"summary":`+shown+`}}`),
		`{"revision":"5","task":{`+head+`"pinned":true,"lifecycle":"running","agent":`+shown+`}}`)
	h.exact("task.registry.observe", h.of(`{"taskId":"t","context":{"summary":`+source+`}}`),
		`{"revision":"6","task":{`+head+`"pinned":true,"lifecycle":"running","agent":`+shown+`,"context":`+source+`}}`)
	whole := head + `"pinned":true,"lifecycle":"running","agent":` + shown + `,"context":` + source + `,"conversationUrl":"https://chatgpt.com/c/1"}`
	h.exact("task.registry.observe", h.of(`{"taskId":"t","conversation":{"url":"https://chatgpt.com/c/1"}}`), `{"revision":"6","task":{`+whole+`}`)
	h.exact("task.registry.read", `{}`, `{"revision":"6","tasks":[{`+whole+`]}`)
	ticket := h.send("task.registry.cancel", h.of(`{"taskId":"t"}`))
	var issued wire.TaskRegistryTicket
	if err := json.Unmarshal(ticket.Data, &issued); err != nil || string(ticket.Data) != `{"revision":"6","ticket":"`+issued.Ticket+`"}` {
		t.Fatal(string(ticket.Data), err)
	}
	h.exact("task.registry.cancelled", `{"ticket":"`+issued.Ticket+`","result":"cancelled"}`,
		`{"revision":"7","task":{`+strings.Replace(whole, `"lifecycle":"running"`, `"lifecycle":"cancelled"`, 1)+`}`)
	h.exact("task.registry.observe", h.of(`{"taskId":"t","agent":{}}`), `{"revision":"8","task":{`+
		head+`"pinned":true,"lifecycle":"cancelled","context":`+source+`,"conversationUrl":"https://chatgpt.com/c/1"}}`)
	h.exact("task.registry.close", h.of(`{"taskId":"t"}`), `{"revision":"9"}`)
	h.exact("task.registry.drain", `{}`, `{"revision":"9"}`)
}
