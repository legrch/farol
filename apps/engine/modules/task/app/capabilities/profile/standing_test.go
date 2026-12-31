package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestStandingFollowsTheAdmissionOfThisRun(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	if f.profile.Standing(context.Background(), scope.Turn) {
		t.Fatal("an unselected turn stands")
	}
	if _, err := f.run(t, scope, task.Create); err != nil {
		t.Fatal(err)
	}
	if f.profile.Standing(context.Background(), scope.Turn) {
		t.Fatal("standing without an admission")
	}
	f.routes[0].current = &scope.Turn
	if !f.profile.Standing(context.Background(), scope.Turn) {
		t.Fatal("a held admission does not stand")
	}
}
