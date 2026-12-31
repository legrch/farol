package agent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/agent"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFactsThatRefuseTouchNoHost(t *testing.T) {
	broken := errors.New("publication in doubt")
	for name, c := range map[string]struct {
		change func(*world)
		want   error
	}{
		"journal only": {func(w *world) { w.facts.Grant.JournalOnly = true }, task.ErrUnavailable},
		"commands":     {func(w *world) { w.facts.Grant.FullShell = false }, task.ErrFullAccess},
		"exclusion":    {func(w *world) { w.facts.Grant.Excluded = []string{"work"} }, task.ErrAgentWorkspace},
		"no folder": {func(w *world) {
			w.facts = publication.AgentFacts{Grant: publication.Grant{FullShell: true, Generation: 1}}
		}, task.ErrAgentWorkspace},
		"unread": {func(w *world) { w.factsErr = broken }, broken},
	} {
		w := newWorld()
		c.change(w)
		service := w.service(t)
		_, prepared := service.Prepare(context.Background(), agent.PrepareQuery{})
		_, listed := service.Projects(context.Background(), agent.ProjectsQuery{})
		if !errors.Is(prepared, c.want) || !errors.Is(listed, c.want) || prepared.Error() != c.want.Error() || len(w.calls) != 0 {
			t.Error(name, prepared, listed, w.calls)
		}
	}
}
