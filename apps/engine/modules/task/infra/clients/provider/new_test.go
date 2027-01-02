package provider

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestClientMakesAGateOfItsOwnForEachDispatch(t *testing.T) {
	recorded := 0
	record := func(context.Context, task.Reference) error { recorded++; return nil }
	first, second := Client{}.New(record), Client{}.New(record)
	if err := first.Close(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := second.Record(context.Background(), task.Reference{}); err != nil || recorded != 1 {
		t.Fatal("the end of one gate reached another", err, recorded)
	}
}
