package handoff

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const id24 = "t-0123456789abcdef01234567"

func TestAcceptedIsNotStarted(t *testing.T) {
	for name, c := range map[string]struct {
		receipt task.Receipt
		status  string
		code    string
	}{
		"started":   {task.Receipt{State: task.Known}, "ok", ""},
		"not known": {task.Receipt{State: task.Uncertain}, "unknown", "TASK_OUTCOME_UNKNOWN"},
		"refused": {task.Receipt{
			State: task.Rejected,
			Code:  "TASK_AUTHORITY_REFUSED",
		}, "refused", "TASK_AUTHORITY_REFUSED"},
		"refused and silent": {task.Receipt{State: task.Rejected}, "refused", "TASK_STATE_REFUSED"},
	} {
		tasks := &scripted{}
		tasks.receipt = c.receipt
		out := call(t, methods(tasks), "task.handoff.create", "operation", creation(), nil)
		var made struct {
			Accepted bool `json:"accepted"`
		}
		if out.Status != c.status || out.Code != c.code || json.Unmarshal(out.Data, &made) != nil || !made.Accepted {
			t.Fatal(name, out.Status, out.Code, string(out.Data))
		}
	}
}

func TestEveryChangeCarriesItsNamesAndTheCertaintyOfItsReceipt(t *testing.T) {
	for name, told := range map[string]string{
		"task.handoff.message":  "message operation t-0123456789abcdef01234567 dispatch go on",
		"task.handoff.continue": "continue operation t-0123456789abcdef01234567 dispatch go on",
		"task.handoff.stop":     "stop operation t-0123456789abcdef01234567 dispatch",
	} {
		for how, c := range map[string]struct {
			receipt task.Receipt
			status  string
			code    string
		}{
			"taken":     {task.Receipt{State: task.Known}, "ok", ""},
			"not known": {task.Receipt{State: task.Uncertain}, "unknown", "TASK_OUTCOME_UNKNOWN"},
			"never known": {task.Receipt{
				State: task.Uncertain,
				Code:  task.NeverKnown,
			}, "unknown", "TASK_OUTCOME_NEVER_KNOWN"},
			"not sent": {task.Receipt{
				State: task.Rejected,
				Code:  task.NotSent,
			}, "refused", "TASK_NOT_SENT"},
		} {
			tasks := &scripted{}
			tasks.receipt = c.receipt
			out := call(t, methods(tasks), name, "operation", change(name), nil)
			if out.Status != c.status || out.Code != c.code || len(out.Data) == 0 || tasks.message != told {
				t.Fatal(name, how, out.Status, out.Code, string(out.Data), tasks.message)
			}
		}
		// A change with nothing to name its turn is not a request.
		tasks := &scripted{}
		body := change(name)
		delete(body, "dispatchId")
		said(t, call(t, methods(tasks), name, "operation", body, nil), "refused", "invalid_ingress_request")
		said(t, call(t, methods(tasks), name, "", change(name), nil), "refused", "invalid_ingress_request")
		if tasks.called != 0 {
			t.Fatal(name, "something ran")
		}
	}
}
