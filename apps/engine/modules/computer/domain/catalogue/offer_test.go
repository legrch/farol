package catalogue

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestJudge(t *testing.T) {
	for name, test := range map[string]struct {
		capabilities []string
		codex        bool
		want         error
	}{
		"none":                       {nil, false, nil},
		"unknown methods":            {[]string{"core.other", "core.other"}, false, nil},
		"part of the mutations":      {mutations[:2], false, ErrMutations},
		"part of the processes":      {processes[1:], false, ErrProcesses},
		"codex without a selection":  {[]string{selectedRead}, false, ErrCodex},
		"a selection without codex":  {nil, true, ErrCodex},
		"codex twice":                {[]string{selectedRead, selectedRead}, true, ErrCodex},
		"codex":                      {[]string{selectedRead}, true, nil},
		"task effect, not all reads": {set(taskReads[1:], taskEffect[:1]), false, ErrTasks},
		"task effect alone":          {taskEffect[:1], false, ErrTasks},
		"a task method twice":        {set(taskReads, taskReads[:1]), false, ErrTasks},
		"part of the task reads":     {taskReads[:2], false, nil},
		"codex is judged first":      {set(taskEffect, mutations[:1]), true, ErrCodex},
		"tasks before mutations":     {set(taskEffect, mutations[:1]), false, ErrTasks},
		"mutations before processes": {set(processes[:1], mutations[:1]), false, ErrMutations},
	} {
		offer, err := Judge(test.capabilities, test.codex)
		if !errors.Is(err, test.want) || test.want == nil && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && len(Served(offer)) != len(Served(Offer{})) {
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
		"changes": {changes, "0", true}, "commands": {runs, "0", true}, "both": {slices.Concat(changes, runs), "00", true},
		"no number": {changes, "", true}, "reads": {nil, "0", false}, "a generation": {changes, "1", false},
	} {
		opened := connector.Opened{}
		opened.Endpoint.Binding.ConnectorGeneration = c.generation
		_, err := Eligible(c.capabilities, opened)
		if c.refused != (err != nil) || err != nil && failure.Of(err) != failure.Refused {
			t.Error(name, err)
		}
	}
}
