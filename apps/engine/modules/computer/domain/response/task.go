package response

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// TaskUnknown is the code of a task request whose outcome nobody can tell, and
// TaskUnread that of a look at the tasks that gave nothing.
const (
	TaskUnknown = "TASK_OUTCOME_UNKNOWN"
	TaskUnread  = "TASK_OBSERVATION_UNKNOWN"
)

// Task judges the answer of one method of the coding tasks, whose wire form
// answers names.
func Task(method string, call Call, reply Reply, answers string, valid Shapes) Verdict {
	unproven := TaskUnread
	if call.OperationID != "" {
		unproven = TaskUnknown
	}
	if (reply.Status == "ok") != (reply.Code == "") || reply.Status == "ok" && !reply.Held ||
		reply.Status != "ok" && !Code(reply.Code) || reply.Held && !valid(answers, reply.Data) {
		return unknown(unproven)
	}
	verdict := Verdict{
		Status: reply.Status,
		Code:   reply.Code,
	}
	data, _ := reply.Data.(*document.Object)
	if !reply.Held {
		return verdict
	}
	// An effect is as certain as its receipt, whatever the envelope says; the
	// receipt read back by operation ID is only data.
	if call.OperationID != "" {
		receipt := data.At("receipt")
		state := receipt.Text("state")
		switch {
		case state != "known":
			if verdict.Status = "refused"; reply.Status == "unknown" || state == "outcome_unknown" {
				verdict.Status = "unknown"
			}
			if verdict.Code == "" {
				verdict.Code = receipt.Text("code")
			}
			if verdict.Code == "" {
				if verdict.Code = "TASK_STATE_REFUSED"; verdict.Status == "unknown" {
					verdict.Code = unproven
				}
			}
		case reply.Status != "ok":
			return unknown(unproven)
		}
	}
	if crossed(method, call, data, verdict.Status == "ok") {
		return unknown(unproven)
	}
	// A receipt can carry the worker's whole text. Only a status read gives that
	// text out, where it was asked for.
	if verdict.Data = data; has(data, "receipt") {
		verdict.Data = data.With("receipt", data.At("receipt").Without("result"))
	}
	return verdict
}

// crossed is an answer about another task, turn or operation than the one asked
// for, or one that contradicts itself.
func crossed(method string, call Call, data *document.Object, ok bool) bool {
	other := func(name string) bool { return data.Text(name) != call.Body.Text(name) }
	switch method {
	// The reason says why there is no project, so it is there exactly then.
	case "task.handoff.catalogue":
		return (len(data.List("projects")) == 0) != has(data, "reason")
	case "task.handoff.list":
		rows, limit := data.List("rows"), call.Body.Count("limit")
		if limit == 0 {
			limit = 50
		}
		seen := map[string]bool{}
		for _, value := range rows {
			row, _ := value.(*document.Object)
			seen[row.Text("taskId")] = true
		}
		return uint64(len(rows)) > limit || len(seen) != len(rows)
	case "task.handoff.status":
		return data.Text("row.taskId") != call.Body.Text("taskId")
	case "task.handoff.result":
		return other("taskId") || other("dispatchId")
	case "task.handoff.operation":
		return other("operationId")
	// A turn is named after the operation that started it.
	case "task.handoff.create":
		return has(data, "dispatchId") && data.Text("dispatchId") != call.OperationID || ok && !data.Flag("accepted")
	case "task.handoff.continue":
		return other("taskId") || ok && (!data.Flag("accepted") || data.Text("dispatchId") != call.OperationID)
	case "task.handoff.message":
		return other("taskId") || ok && (!data.Flag("accepted") || has(data, "dispatchId") && other("dispatchId"))
	case "task.handoff.stop":
		return other("taskId") || ok && !data.Flag("requested")
	}
	return false
}
