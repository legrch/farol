package catalogue

import (
	"errors"
	"testing"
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
