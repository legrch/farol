package outcome

import (
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Every recorded word that a class and a code alone decide. Repeated operation
// IDs and the order of the calls are the registry's, which reads them too.
func TestFailedIsTheRecordedOne(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/mcp-golden/failure-words.json")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := document.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	reads := strings.Fields("task.codex.selected.read task.handoff.catalogue task.handoff.list task.handoff.status task.handoff.result task.handoff.operation")
	effects := strings.Fields("task.handoff.create task.handoff.message task.handoff.continue task.handoff.stop")
	own := strings.Fields("computer.workspace.write computer.workspace.edit computer.workspace.mutation.read computer.workspace.remove computer.process.start computer.process.read computer.process.cancel computer.connector.verification operation.log.lookup")
	offer, err := catalogue.Judge(append(append(reads, effects...), own...), true)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]catalogue.Kind{}
	for _, tool := range catalogue.Served(offer) {
		kinds[tool.Name] = tool.Kind
	}
	compared := 0
	list := rows.([]any)
	for i, value := range list {
		row := value.(*document.Object)
		if row.Text("status") == "" {
			continue
		}
		compared++
		got := Failed(row.Text("tool"), kinds[row.Text("tool")], Failure{
			Status: row.Text("status"), Code: row.Text("code"), Reason: row.Text("engine.nativeRefusalReason"),
			Write: true, Resent: i >= len(list)-6 && (len(list)-i)%2 == 1,
		})
		if got != row.Text("message") {
			t.Errorf("%d %s %s\ngot  %s\nwant %s", i, row.Text("tool"), row.Text("code"), got, row.Text("message"))
		}
	}
	if compared < 250 {
		t.Errorf("%d rows", compared)
	}
}

// What an effect is told never claims more than is known.
func TestFailedNeverClaimsTooMuch(t *testing.T) {
	for _, kind := range []catalogue.Kind{catalogue.Change, catalogue.Start, catalogue.Cancel, catalogue.Task} {
		lost := Failed("x", kind, Failure{Status: "unknown", Code: "GOLDEN_UNLISTED"})
		if lost != maybe[kind] || strings.Contains(lost, "nothing.") {
			t.Errorf("%s: %q", kind, lost)
		}
		refused := Failed("x", kind, Failure{Status: "refused", Code: "GOLDEN_UNLISTED"})
		resent := Failed("x", kind, Failure{Status: "refused", Code: "GOLDEN_UNLISTED", Resent: true})
		if !strings.HasPrefix(refused, not[kind]) || !strings.Contains(resent, before[kind]) {
			t.Errorf("%s: %q, %q", kind, refused, resent)
		}
	}
}
