package catalogue

import (
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const lists = "../../../../../../tests/fixtures/mcp-golden/tools-list/"

func set(groups ...[]string) (all []string) {
	for _, group := range groups {
		all = append(all, group...)
	}
	return all
}

// The bytes that a connection answers tools/list with, whatever it can serve.
func TestListIsTheRecordedOne(t *testing.T) {
	raw, err := os.ReadFile(lists + "all.json")
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := document.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	want, got := string(document.Compact(recorded)), string(List())
	if got != want {
		at := 0
		for at < min(len(got), len(want)) && got[at] == want[at] {
			at++
		}
		t.Errorf("differs at %d\ngot  %.200s\nwant %.200s", at, got[at:], want[at:])
	}
}

// A row holds all that the list, the check and the dispatch need of it.
func TestEveryRowIsWhole(t *testing.T) {
	offer, err := Judge(set(mutations, processes, jobs, taskReads, taskEffect, []string{"computer.workspace.remove", "computer.connector.verification", "operation.log.lookup"}))
	if err != nil {
		t.Fatal(err)
	}
	offer.Commands = authority.FullCommands
	names := map[string]bool{}
	for _, tool := range All() {
		if names[tool.Name] || tool.Name == "" || tool.Description == "" || tool.Method == "" || tool.Asks == "" && tool.Family != Connection || tool.Answers == "" ||
			tool.Family == "" || tool.Kind == "" || tool.Input.Kind != "object" {
			t.Errorf("%q lacks something", tool.Name)
		}
		names[tool.Name] = true
		if !offer.Offers(tool) {
			t.Errorf("%s is not offered where everything is served", tool.Name)
		}
		if !tool.Always && (Offer{}).Offers(tool) {
			t.Errorf("%s is offered without %s", tool.Name, tool.Method)
		}
	}
	for kind, effect := range map[Kind]bool{
		Read:   false,
		Change: true,
		Start:  true,
		Cancel: true,
		Input:  true,
		Task:   true,
	} {
		if kind.Effect() != effect {
			t.Error(kind)
		}
	}
}
