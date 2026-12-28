package work

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// all are the tasks of the closed set over one operation.
func all(do owned[command, result]) map[string]Task {
	of := func(name string) command { return command{name} }
	return map[string]Task{
		"find": Find(do, of("find")), "retain": Retain(do, of("retain")), "verify": Verify(do, of("verify")),
		"discard": Discard(do, of("discard")), "reclaim": Reclaim(do, of("reclaim")), "settle": Settle(do, of("settle")),
		"prepare": Prepare(do, of("prepare")), "launch": Launch(do, of("launch")), "unprepare": Unprepare(do, of("unprepare")),
		"sweep":    Sweep(do, of("sweep")),
		"download": Download(do, func(func(int64), func()) command { return of("download") }),
	}
}

func TestEachTaskKnowsHowItRuns(t *testing.T) {
	tasks := all(done)
	if len(tasks) != 11 {
		t.Error(len(tasks))
	}
	for name, task := range tasks {
		if task.online != (name == "find" || name == "download") || task.beside != (name == "sweep") {
			t.Errorf("%s: online %v, beside %v", name, task.online, task.beside)
		}
		b := benchOf(t)
		at := b.end(b.start(task))
		if got, ok := at.Result.(*result); at.State != Done || !ok || got.of != name || at.Failure != nil {
			t.Errorf("%s: %+v", name, at)
		}
	}
}

func TestAFailedTaskHasNoResult(t *testing.T) {
	refused := delivery.Refuse(delivery.NoRoom)
	for name, task := range all(func(context.Context, command) (*result, error) { return &result{}, refused }) {
		if got, err := task.run(t.Context(), progress{}); got != nil || !errors.Is(err, refused) {
			t.Error(name, got, err)
		}
	}
}
