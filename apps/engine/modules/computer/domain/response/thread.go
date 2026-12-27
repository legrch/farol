package response

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// threads is what the engine may answer around the read of the selected turn.
var threads = []string{
	"TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_STATE_REFUSED", "TASK_UNAVAILABLE", "TASK_REQUEST_CANCELLED",
	"TASK_OBSERVATION_UNKNOWN", "COMPUTER_SUMMARY_PHASE_ACTIVE", "COMPUTER_UPDATE_DRAIN_ACTIVE",
	"COMPUTER_EXECUTION_FENCE_UNREADABLE", "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED", "COMPUTER_MCP_STOPPING",
}

// Thread judges the answer about the selected Codex turn.
func Thread(call Call, reply Reply, selection *document.Object, answers string, valid Shapes) Verdict {
	if reply.Status != "ok" {
		if !slices.Contains(threads, reply.Code) {
			reply.Code = "selected_codex_read_unavailable"
		}
		return Verdict{Status: reply.Status, Code: reply.Code}
	}
	data, _ := reply.Data.(*document.Object)
	if reply.Code != "" || !reply.Held || data == nil || !valid(answers, data) {
		return unknown("selected_codex_read_response_invalid")
	}
	text, evidence := data.Text("text"), data.Text("resultEvidence")
	complete := evidence == "provider_history"
	if data.Text("lifecycle") != "completed" {
		complete = evidence == "" && text == ""
	}
	if !equal(data.At("selection"), selection) || data.Flag("retained") || !call.Body.Flag("includeResult") && text != "" || !complete {
		return unknown("selected_codex_read_response_crossed")
	}
	return Verdict{Status: "ok", Data: data}
}

// Selection is the turn that a connection was opened with, as the wire has it;
// nil for a connection without one.
func Selection(read *connector.CodexRead) *document.Object {
	if read == nil {
		return nil
	}
	pair := func(key string, value any) document.Pair { return document.Pair{Key: key, Value: value} }
	root := func(root connector.CodexRoot) *document.Object {
		return document.New(pair("path", root.Path), pair("device", root.Device), pair("inode", root.Inode),
			pair("gitCommonDirectory", root.GitCommonDirectory))
	}
	b := read.Binding
	return document.New(
		pair("binding", document.New(
			pair("provider", b.Provider), pair("profileId", b.ProfileID), pair("hostId", b.HostID), pair("projectId", b.ProjectID),
			pair("workspaceId", b.WorkspaceID), pair("project", root(b.Project)), pair("writer", root(b.Writer)),
			pair("modelAlias", b.ModelAlias), pair("model", b.Model), pair("effort", b.Effort), pair("configDigest", b.ConfigDigest),
		)),
		pair("reference", document.New(pair("threadId", read.ThreadID), pair("turnId", read.TurnID))),
	)
}
