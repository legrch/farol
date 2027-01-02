package response

import "testing"

func TestTask(t *testing.T) {
	const create, proceed, message, stop = "task.handoff.create", "task.handoff.continue", "task.handoff.message", "task.handoff.stop"
	effect := call(t, "op", `{"taskId":"t","dispatchId":"d"}`)
	at := func(method string, reply Reply) Verdict { return Task(method, effect, reply, "A", every) }
	look := func(method, body, data string) Verdict {
		return Task(method, call(t, "", body), ok(t, data), "A", every)
	}
	held := func(status, code, data string) Reply {
		reply := ok(t, data)
		reply.Status, reply.Code = status, code
		return reply
	}
	lost, unread := "unknown "+TaskUnknown, "unknown "+TaskUnread
	verdicts(t, cases{
		"created":                {at(create, ok(t, `{"accepted":true,"dispatchId":"op","receipt":{"state":"known"}}`)), "ok"},
		"created as another":     {at(create, ok(t, `{"accepted":true,"dispatchId":"d","receipt":{"state":"known"}}`)), lost},
		"not accepted":           {at(create, ok(t, `{"accepted":false,"receipt":{"state":"known"}}`)), lost},
		"receipt unknown":        {at(create, ok(t, `{"accepted":true,"receipt":{"state":"outcome_unknown","code":"X"}}`)), "unknown X"},
		"receipt without a code": {at(create, ok(t, `{"receipt":{"state":"outcome_unknown"}}`)), lost},
		"receipt refused":        {at(create, held("refused", "X", `{"receipt":{"state":"refused"}}`)), "refused X"},
		"refused, no code":       {at(create, ok(t, `{"receipt":{"state":"refused"}}`)), "refused TASK_STATE_REFUSED"},
		"refused, but known":     {at(create, held("refused", "X", `{"receipt":{"state":"known"}}`)), lost},
		"unknown with refusal":   {at(create, held("unknown", "X", `{"receipt":{"state":"refused"}}`)), "unknown X"},
		"refused, no data": {at(create, Reply{
			Status: "refused",
			Code:   "X",
		}), "refused X"},
		"ok with a code":         {at(create, held("ok", "X", `{}`)), lost},
		"ok without data":        {at(create, Reply{Status: "ok"}), lost},
		"a form not wanted":      {Task(create, effect, ok(t, `{}`), "A", func(string, any) bool { return false }), lost},
		"continued":              {at(proceed, ok(t, `{"taskId":"t","accepted":true,"dispatchId":"op","receipt":{"state":"known"}}`)), "ok"},
		"continued the old turn": {at(proceed, ok(t, `{"taskId":"t","accepted":true,"dispatchId":"d","receipt":{"state":"known"}}`)), lost},
		"told":                   {at(message, ok(t, `{"taskId":"t","accepted":true,"dispatchId":"d","receipt":{"state":"known"}}`)), "ok"},
		"told another task":      {at(message, ok(t, `{"taskId":"u","accepted":true,"receipt":{"state":"known"}}`)), lost},
		"stopped":                {at(stop, ok(t, `{"taskId":"t","requested":true,"receipt":{"state":"known"}}`)), "ok"},
		"stop not requested":     {at(stop, ok(t, `{"taskId":"t","receipt":{"state":"known"}}`)), lost},
		"no project, why":        {look("task.handoff.catalogue", `{}`, `{"projects":[],"reason":"TASK_CAPABILITY_UNAVAILABLE"}`), "ok"},
		"a project":              {look("task.handoff.catalogue", `{}`, `{"projects":[{"projectId":"p"}]}`), "ok"},
		"no project, no reason":  {look("task.handoff.catalogue", `{}`, `{"projects":[]}`), unread},
		"a project and a reason": {look("task.handoff.catalogue", `{}`, `{"projects":[{"projectId":"p"}],"reason":"TASK_CAPABILITY_UNAVAILABLE"}`), unread},
		"listed":                 {look("task.handoff.list", `{"limit":1}`, `{"rows":[{"taskId":"t"}]}`), "ok"},
		"listed too many":        {look("task.handoff.list", `{"limit":1}`, `{"rows":[{"taskId":"t"},{"taskId":"u"}]}`), unread},
		"listed one twice":       {look("task.handoff.list", `{}`, `{"rows":[{"taskId":"t"},{"taskId":"t"}]}`), unread},
		"status of another":      {look("task.handoff.status", `{"taskId":"t"}`, `{"row":{"taskId":"u"}}`), unread},
		"result of another turn": {look("task.handoff.result", `{"taskId":"t","dispatchId":"d"}`, `{"taskId":"t","dispatchId":"e"}`), unread},
		"an old request":         {look("task.handoff.operation", `{"operationId":"x"}`, `{"operationId":"x","receipt":{"state":"outcome_unknown"}}`), "ok"},
	})
	got := look("task.handoff.operation", `{"operationId":"x"}`, `{"operationId":"x","receipt":{"state":"known","result":"text"}}`)
	if has(got.Data.At("receipt"), "result") || got.Data.Text("receipt.state") != "known" {
		t.Error("the worker's text goes out with a receipt")
	}
}
