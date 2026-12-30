package catalogue

import (
	"os"
	"path/filepath"
	"strings"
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

// The bytes that every recorded set of methods was answered with.
func TestListsAreTheRecordedOnes(t *testing.T) {
	remove, status, lookup := []string{"computer.workspace.remove"}, []string{"computer.connector.verification"}, []string{"operation.log.lookup"}
	catalogue, codex := []string{"task.handoff.catalogue"}, []string{selectedRead}
	cases := map[string][]string{
		"none": nil, "mutations": mutations, "mutations-removal": set(mutations, remove), "removal-without-mutations": remove,
		"processes": processes, "connection-status": status, "diagnostic-lookup": lookup, "codex-read": codex,
		"tasks-catalogue": catalogue, "tasks-reads-without-result": {taskReads[0], taskReads[1], taskReads[2], taskReads[4]},
		"tasks-reads": taskReads, "tasks-create-stop": set(taskReads, []string{taskEffect[0], taskEffect[3]}), "tasks": set(taskReads, taskEffect),
		"all": set(mutations, processes, remove, status, lookup, codex, taskReads, taskEffect),
	}
	files, _ := filepath.Glob(lists + "*.json")
	if len(files) != len(cases) {
		t.Fatalf("%d recorded lists", len(files))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		capabilities, known := cases[name]
		raw, err := os.ReadFile(file)
		if err != nil || !known {
			t.Fatal(name, err)
		}
		recorded, err := document.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		offer, err := Judge(capabilities, name == "codex-read" || name == "all")
		if err != nil {
			t.Fatal(name, err)
		}
		want, got := string(document.Compact(recorded)), string(List(Served(offer)))
		if got != want {
			at := 0
			for at < min(len(got), len(want)) && got[at] == want[at] {
				at++
			}
			t.Errorf("%s differs at %d\ngot  %.200s\nwant %.200s", name, at, got[at:], want[at:])
		}
	}
}

// A row holds all that the list, the check and the dispatch need of it.
func TestEveryRowIsWhole(t *testing.T) {
	offer, err := Judge(set(mutations, processes, jobs, taskReads, taskEffect, []string{selectedRead, "computer.workspace.remove", "computer.connector.verification", "operation.log.lookup"}), true)
	if err != nil {
		t.Fatal(err)
	}
	offer.Commands = authority.FullCommands
	names := map[string]bool{}
	for _, tool := range Served(offer) {
		if names[tool.Name] || tool.Name == "" || tool.Description == "" || tool.Method == "" || tool.Asks == "" && tool.Family != Connection && tool.Family != Codex || tool.Answers == "" ||
			tool.Family == "" || tool.Kind == "" || tool.Input.Kind != "object" {
			t.Errorf("%q lacks something", tool.Name)
		}
		names[tool.Name] = true
		if !tool.Always && !offer.Serves(tool.Method) {
			t.Errorf("%s is served without %s", tool.Name, tool.Method)
		}
	}
	if len(names) != len(table) {
		t.Errorf("%d of %d rows", len(names), len(table))
	}
	for kind, effect := range map[Kind]bool{Read: false, Change: true, Start: true, Cancel: true, Input: true, Task: true} {
		if kind.Effect() != effect {
			t.Error(kind)
		}
	}
}

// A client keeps the list it was given, so the mode of the connection shapes no
// tool that both modes serve.
func TestOneCommandListInEveryMode(t *testing.T) {
	offer, err := Judge(set(processes, jobs), false)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[authority.Commands]string{}
	for _, level := range []authority.Commands{authority.WorkspaceCommands, authority.FullCommands} {
		offer.Commands = level
		var both []Tool
		for _, tool := range Served(offer) {
			if tool.Method == jobs[0] || tool.Method == jobs[1] {
				continue
			}
			if tool.Kind == Start && !tool.OpenWorld {
				t.Error(level, "a start stays inside the folders")
			}
			both = append(both, tool)
		}
		listed[level] = string(List(both))
	}
	if listed[authority.WorkspaceCommands] != listed[authority.FullCommands] {
		t.Errorf("the lists differ:\n%s\n%s", listed[authority.WorkspaceCommands], listed[authority.FullCommands])
	}
}
