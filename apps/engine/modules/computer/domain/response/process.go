package response

import (
	"encoding/base64"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
)

const (
	invalidProcess = "invalid_connector_process_response"
	// maximumOutput is the most a command may write, and pageBytes the most one
	// look gives of either stream.
	maximumOutput = 4 << 20
	pageBytes     = 64 << 10
)

// natives are the reasons the system may have for refusing a command.
var natives = []string{
	"admission_policy", "confinement_policy", "executable_integrity", "workspace_root_identity", "cwd_fence",
	"directory_policy", "filesystem_policy", "runtime_integrity", "helper_preflight", "unclassified",
}

// Process judges the answer to the start of a command, a look at one or its
// cancel, whose wire form answers names.
func Process(call Call, reply Reply, answers string, valid Shapes) Verdict {
	if reply.Status != "ok" {
		if reply.Held || !Code(reply.Code) {
			return unknown(invalidProcess)
		}
		verdict := Verdict{Status: reply.Status, Code: reply.Code}
		if reply.Code == "PROCESS_NATIVE_REFUSED" {
			if verdict.NativeRefusalReason = reply.NativeRefusalReason; !slices.Contains(natives, reply.NativeRefusalReason) {
				verdict.NativeRefusalReason = "unclassified"
			}
		}
		return verdict
	}
	data, _ := reply.Data.(*document.Object)
	if reply.Code != "" || !reply.Held || data == nil || !valid(answers, data) ||
		!within(call.Execution, data.At("execution")) || data.Text("callId") != call.ID {
		return unknown(invalidProcess)
	}
	operation := call.Body.Text("operationId")
	if operation == "" {
		operation = call.OperationID
	}
	if data.Text("operationId") != operation || has(call.Body, "handle") && data.Text("handle") != call.Body.Text("handle") {
		return unknown(invalidProcess)
	}
	switch answers {
	case "ComputerConnectorProcessResult":
		if !consistent(data, call.Body) {
			return unknown(invalidProcess)
		}
		if data.Text("state") == "unknown" {
			return Verdict{Status: "unknown", Code: "PROCESS_OBSERVATION_UNKNOWN", Data: data}
		}
	case "ComputerConnectorProcessCancelled":
		if data.Text("cancelOperationId") != call.OperationID {
			return unknown(invalidProcess)
		}
		if data.Text("status") == "unknown" {
			return Verdict{Status: "unknown", Code: "PROCESS_CANCEL_UNKNOWN", Data: data}
		}
	}
	return Verdict{Status: "ok", Data: data}
}

// paged says that one stream's part starts where it was asked from and that its
// counts agree.
func paged(data, body *document.Object, stream string) bool {
	encoded := data.Text(stream + "Base64")
	part, err := base64.StdEncoding.Strict().DecodeString(encoded)
	offset, next, total := outcome.Decimal(data.Text(stream+"Offset")), outcome.Decimal(data.Text(stream+"Next")), outcome.Decimal(data.Text(stream+"Bytes"))
	return err == nil && base64.StdEncoding.EncodeToString(part) == encoded && len(part) <= pageBytes &&
		data.Text(stream+"Offset") == body.Text(stream+"Offset") &&
		max(offset, next, total) <= maximumOutput && next == offset+uint64(len(part)) && next <= total
}

// consistent says that a look at a command can be true, as the engine's own
// reader builds it, its lasting unknown state included.
func consistent(data, body *document.Object) bool {
	if !paged(data, body, "stdout") || !paged(data, body, "stderr") ||
		outcome.Decimal(data.Text("stdoutBytes"))+outcome.Decimal(data.Text("stderrBytes")) > maximumOutput {
		return false
	}
	root, group, descendants := data.Text("rootState"), data.Text("groupCleanup"), data.Text("descendantCleanup")
	code, signal, coded := number(data, "exitCode"), number(data, "exitSignal"), has(data, "exitCode")
	if root == "running" {
		if data.Flag("rootWaited") || coded || signal != 0 || group == "confirmed" || descendants == "confirmed" {
			return false
		}
	} else if !data.Flag("rootWaited") || group == "pending" || descendants == "pending" ||
		coded && (code > 255 || signal != 0) || !coded && (signal < 1 || signal > 128) {
		return false
	}
	supervisor, supervised, drained := data.Text("supervisorState"), has(data, "supervisorState"), data.Flag("outputDrained")
	// A supervisor's exit witnesses the command's exit and drained output, not
	// the cleanup.
	if supervisor == "exited" && (root != "exited" || !drained) {
		return false
	}
	unverified := group == "unverified" || descendants == "unverified"
	switch data.Text("state") {
	case "unknown":
		return true
	case "terminal":
		return root == "exited" && group == "confirmed" && descendants == "confirmed" && drained && (!supervised || supervisor == "exited")
	case "exited":
		return root == "exited" && drained && supervisor == "exited" && unverified
	case "running":
		return root == "exited" && supervisor == "running" ||
			root == "running" && !unverified && (!supervised || supervisor == "running")
	}
	return false
}
