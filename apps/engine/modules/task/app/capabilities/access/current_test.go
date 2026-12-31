package access_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestOnlyAWholeLiveGrantOfThisLifetimeIsCurrent(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*handofffixture.Engine)
		want   error
	}{
		"live":       {func(*handofffixture.Engine) {}, nil},
		"withdrawn":  {func(e *handofffixture.Engine) { e.Published = task.ErrState }, task.ErrUnavailable},
		"unselected": {func(e *handofffixture.Engine) { e.Grant.Selection = nil }, task.ErrUnavailable},
		"no sight":   {func(e *handofffixture.Engine) { e.Grant.See = false }, task.ErrUnavailable},
		"expired":    {func(e *handofffixture.Engine) { e.Grant.ExpiresAt = e.Now() }, task.ErrUnavailable},
		"lifetime":   {func(e *handofffixture.Engine) { e.Grant.Origin.BackendGeneration = "other" }, task.ErrUnavailable},
	} {
		e := handofffixture.Start(t)
		c.change(e)
		grants := e.Saved.HandoffGrants
		if c.want != nil && e.Grant.Selection == nil {
			grants = unselected{e}
		}
		if grant, err := e.Access.Current(context.Background(), grants); err != c.want || (grant != nil) != (c.want == nil) {
			t.Fatal(name, grant, err)
		}
	}
}

// unselected is a route that chose nothing, which the engine of the fixture
// cannot publish.
type unselected struct{ e *handofffixture.Engine }

func (u unselected) Current(context.Context) (*capability.HandoffGrant, error) {
	grant := u.e.Grant
	grant.Authority = handofffixture.Proofless{}
	return &grant, nil
}
