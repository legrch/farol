package catalogue

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestJudge(t *testing.T) {
	for name, test := range map[string]struct {
		capabilities []string
		want         error
	}{
		"none":                       {nil, nil},
		"unknown methods":            {[]string{"core.other", "core.other"}, nil},
		"part of the mutations":      {mutations[:2], domain.ErrMutations},
		"part of the processes":      {processes[1:], domain.ErrProcesses},
		"task effect, not all reads": {set(taskReads[1:], taskEffect[:1]), domain.ErrTasks},
		"task effect alone":          {taskEffect[:1], domain.ErrTasks},
		"a task method twice":        {set(taskReads, taskReads[:1]), domain.ErrTasks},
		"part of the task reads":     {taskReads[:2], nil},
		"tasks before mutations":     {set(taskEffect, mutations[:1]), domain.ErrTasks},
		"mutations before processes": {set(processes[:1], mutations[:1]), domain.ErrMutations},
	} {
		offer, err := Judge(test.capabilities)
		if !errors.Is(err, test.want) || test.want == nil && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && slices.ContainsFunc(All(), func(tool Tool) bool { return !tool.Always && offer.Offers(tool) }) {
			t.Errorf("%s: a refused offer serves tools", name)
		}
	}
}

// An engine that changes files or runs commands tells connectors apart by their
// generation, so zero is none.
func TestAZeroGenerationIsRefusedForEffects(t *testing.T) {
	changes := []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"}
	runs := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	for name, c := range map[string]struct {
		capabilities []string
		generation   string
		refused      bool
	}{
		"changes":      {changes, "0", true},
		"commands":     {runs, "0", true},
		"both":         {slices.Concat(changes, runs), "00", true},
		"no number":    {changes, "", true},
		"reads":        {nil, "0", false},
		"a generation": {changes, "1", false},
	} {
		opened := connector.Opened{}
		opened.Endpoint.Binding.ConnectorGeneration = c.generation
		_, err := Eligible(c.capabilities, opened)
		if c.refused != (err != nil) || err != nil && failure.Of(err) != failure.Refused {
			t.Error(name, err)
		}
	}
}

func TestLocalEndpointHasNoDesktopOrElevatedCalls(t *testing.T) {
	methods := map[string]bool{}
	for _, tool := range All() {
		methods[tool.Method] = true
	}
	for _, name := range []string{"computer.claude.observe", "operation.log.append", "operation.log.flush", "operation.log.labels", "operation.log.lookup"} {
		methods[name] = true
	}
	Restrict(identity.ClaudeLocal, authority.Policy{
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search, authority.Shell},
		Commands:     authority.WorkspaceCommands,
	}, methods)
	if !methods["computer.workspace.read"] || !methods["computer.process.start"] || methods["computer.workspace.write"] || methods["computer.connector.verification"] || methods["computer.claude.observe"] || methods["computer.process.input"] {
		t.Fatal(methods)
	}
	if !methods["operation.log.append"] || !methods["operation.log.flush"] || !methods["operation.log.lookup"] || methods["operation.log.labels"] {
		t.Fatal("the calls of local Claude are not recorded, or it is told every folder", methods)
	}
	for _, tool := range All() {
		if tool.Family == Tasks && methods[tool.Method] {
			t.Fatal(tool.Name)
		}
	}
}

func TestLocalOnlyShowsSandboxedCommands(t *testing.T) {
	before := string(List())
	caps := slices.Concat(processes, jobs)
	offer, err := Judge(caps)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []authority.Commands{authority.NoCommands, authority.FullCommands, authority.WorkspaceCommands} {
		offer.Commands = mode
		_, tools, listed := offer.ForClaude()
		if strings.Contains(string(listed), "full") || strings.Contains(string(listed), "computer_shell_input") || strings.Contains(string(listed), "keepStdinOpen") {
			t.Fatal(string(listed))
		}
		if got := slices.ContainsFunc(tools, func(tool Tool) bool { return tool.Method == "computer.process.start" }); got != (mode == authority.WorkspaceCommands) {
			t.Fatal(mode, string(listed))
		}
	}
	if string(List()) != before {
		t.Fatal("modified the shared tools")
	}
}
