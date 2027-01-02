package handoff

import (
	"reflect"
	"strings"
	"testing"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAResultCarriesItsWholeText(t *testing.T) {
	whole := strings.Repeat("x", 65536)
	for text, told := range map[string]string{
		whole:      whole,
		"":         "",
		"cut \xff": `cut �`,
	} {
		for _, observed := range []bool{false, true} {
			tasks := &scripted{ended: &handoffsvc.ReadHandoffResultResult{
				TaskID:     id24,
				DispatchID: "dispatch",
				Lifecycle:  task.Completed,
				Retained:   true,
				Observed:   observed,
				Text:       text,
			}}
			answers(t, call(t, methods(tasks), "task.handoff.result", "", map[string]string{
				"taskId":     id24,
				"dispatchId": "dispatch",
			}, nil), "ok",
				`{"taskId":"`+id24+`","dispatchId":"dispatch","lifecycle":"completed","retained":true,"observed":`+map[bool]string{
					true:  "true",
					false: "false",
				}[observed]+`,"text":"`+told+`"}`)
			if !reflect.DeepEqual(tasks.asked, handoffsvc.ReadHandoffResultCommand{
				TaskID:     id24,
				DispatchID: "dispatch",
			}) {
				t.Fatal(tasks.asked)
			}
		}
	}
}
