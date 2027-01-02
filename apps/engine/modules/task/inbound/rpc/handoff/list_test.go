package handoff

import (
	"reflect"
	"testing"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAPageNamesItsRowsAndTheNext(t *testing.T) {
	tasks := &scripted{}
	answers(t, call(t, methods(tasks), "task.handoff.list", "", struct{}{}, nil), "ok", `{"rows":[]}`)
	if !reflect.DeepEqual(tasks.asked, handoffsvc.ListHandoffsQuery{}) {
		t.Fatal(tasks.asked)
	}
	tasks.listed = &handoffsvc.ListHandoffsResult{
		Next: id24,
		Rows: []handoffsvc.Row{
			{TaskID: id24, Lifecycle: task.Running, Revision: 7},
			{
				TaskID:          id24,
				DispatchID:      "dispatch",
				Lifecycle:       task.Unknown,
				Pending:         task.Create,
				CancelRequested: true,
				Revision:        1<<64 - 1,
			},
		},
	}
	answers(t, call(t, methods(tasks), "task.handoff.list", "", map[string]any{
		"limit":  5,
		"cursor": id24,
	}, nil), "ok",
		`{"rows":[{"taskId":"`+id24+`","lifecycle":"running","cancelRequested":false,"revision":"7"},`+
			`{"taskId":"`+id24+`","dispatchId":"dispatch","lifecycle":"outcome_unknown","pending":"create","cancelRequested":true,"revision":"18446744073709551615"}],"next":"`+id24+`"}`)
	if !reflect.DeepEqual(tasks.asked, handoffsvc.ListHandoffsQuery{
		Limit:  5,
		Cursor: id24,
	}) {
		t.Fatal(tasks.asked)
	}
}
