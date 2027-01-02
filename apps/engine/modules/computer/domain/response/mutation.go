package response

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
)

// MutationUnknown is the code of a change whose outcome nobody can tell.
const MutationUnknown = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"

const invalidMutation = "invalid_connector_mutation_response"

// failed is what a recorded change can have failed with, by code and by source.
var failed = map[string]bool{
	"WORKSPACE_INVALID_REQUEST":            true,
	"WORKSPACE_POLICY_TOO_LARGE":           true,
	"WORKSPACE_MUTATION_CANCELLED":         true,
	"WORKSPACE_HELPER_UNTRUSTED":           true,
	"WORKSPACE_INTERPRETER_UNTRUSTED":      true,
	"WORKSPACE_PATH_REFUSED":               true,
	"WORKSPACE_ROOT_CHANGED":               true,
	"WORKSPACE_NOT_FOUND":                  true,
	"WORKSPACE_NOT_A_FILE":                 true,
	"WORKSPACE_FILE_TOO_LARGE":             true,
	"WORKSPACE_MUTATION_CONFLICT":          true,
	"WORKSPACE_NOT_TEXT":                   true,
	"WORKSPACE_EDIT_NO_MATCH":              true,
	"WORKSPACE_EDIT_NOT_UNIQUE":            true,
	"WORKSPACE_EDIT_OVERLAP":               true,
	"WORKSPACE_HELPER_FAILED":              true,
	"WORKSPACE_METADATA_NOT_KEPT":          true,
	"COMPUTER_AUTHORITY_STORE_UNAVAILABLE": true,
	"COMPUTER_PARTICIPANT_NOT_FOUND":       true,
	"COMPUTER_APPROVAL_NOT_FOUND":          true,
	"AUTHORITY_OWNER_MISMATCH":             true,
	"AUTHORITY_TASK_MISMATCH":              true,
	"AUTHORITY_COMPUTER_MISMATCH":          true,
	"AUTHORITY_EXPIRED":                    true,
	"AUTHORITY_INFLATION_DENIED":           true,
	"AUTHORITY_CAPABILITY_DENIED":          true,
	"AUTHORITY_PATH_DENIED":                true,
	"AUTHORITY_NETWORK_DENIED":             true,
	"AUTHORITY_COMMAND_DENIED":             true,
	"AUTHORITY_MUTATION_OWNERSHIP_DENIED":  true,
}

var sources = map[string]bool{
	"native-workspace":  true,
	"operation-store":   true,
	"computer-approval": true,
	"task-admission":    true,
	"task-grant":        true,
	"owner-restriction": true,
	"role":              true,
	"computer-policy":   true,
	"native-host":       true,
	"authority-store":   true,
}

// Mutation judges the answer to a change of a file, or to a look at one.
func Mutation(call Call, reply Reply, valid Shapes) Verdict {
	if reply.Status != "ok" {
		if reply.Held || !Code(reply.Code) {
			return unknown(invalidMutation)
		}
		verdict := Verdict{
			Status: reply.Status,
			Code:   reply.Code,
		}
		// The engine explains only its own refused write authority so. Anything
		// else keeps the plain code: the reason never upgrades a refusal.
		if reply.Status == "refused" && reply.RefusalReason == "workspace_read_only" &&
			(reply.Code == "AUTHORITY_CAPABILITY_DENIED" || reply.Code == "AUTHORITY_PATH_DENIED") {
			verdict.RefusalReason = reply.RefusalReason
		}
		return verdict
	}
	data, _ := reply.Data.(*document.Object)
	if reply.Code != "" || !reply.Held || data == nil || !valid("ComputerConnectorMutationResponse", data) ||
		!recorded(call, data) {
		return unknown(invalidMutation)
	}
	switch phase, failure := data.Text("phase"), data.At("failure"); {
	case phase == "completed":
		if failure != nil || !received(call, data) {
			return unknown(invalidMutation)
		}
		return Verdict{
			Status: "ok",
			Data:   data,
		}
	case has(data, "receipt") || has(data, "removeReceipt") || failure == nil:
		return unknown(invalidMutation)
	case phase == "failed":
		if !failed[failure.Text("code")] || !sources[failure.Text("source")] {
			return unknown(invalidMutation)
		}
		return Verdict{
			Status: "refused",
			Code:   failure.Text("code"),
			Data:   data,
		}
	default:
		source := failure.Text("source")
		if failure.Text("code") != MutationUnknown || source != "native-workspace" && source != "operation-store" {
			return unknown(invalidMutation)
		}
		return Verdict{
			Status: "unknown",
			Code:   MutationUnknown,
			Data:   data,
		}
	}
}

// effect is the kind of change a call asks for, empty for a look at one.
func effect(call Call) string {
	switch {
	case call.OperationID == "":
		return ""
	case has(call.Body, "content"):
		return "write"
	case has(call.Body, "edits"):
		return "edit"
	}
	return "remove"
}

// recorded says that a record is of this operation, and that an effect was
// recorded for this very call.
func recorded(call Call, data *document.Object) bool {
	operation := call.OperationID
	if operation == "" {
		operation = call.Body.Text("operationId")
	}
	origin := data.At("origin")
	if !within(call.Execution, data.At("execution")) || data.Text("callId") != call.ID || data.Text("operationId") != operation ||
		data.Text("workspaceId") != call.Body.Text("workspaceId") || data.Text("relativePath") != call.Body.Text("relativePath") ||
		origin.Text("execution.ownerId") != call.Execution.Text("ownerId") ||
		origin.Text("binding.profileId") != call.Binding.Text("profileId") ||
		outcome.Decimal(origin.Text("binding.connectorGeneration")) == 0 {
		return false
	}
	kind := effect(call)
	return kind == "" || within(call.Binding, origin.At("binding")) && within(call.Execution, origin.At("execution")) &&
		origin.Text("callId") == call.ID && origin.Text("operation") == kind
}

// received says that the receipt of a completed change is one of that change.
func received(call Call, data *document.Object) bool {
	kind, done := effect(call), data.Text("origin.operation")
	name, other := "receipt", "removeReceipt"
	if done == "remove" {
		name, other = other, name
	}
	receipt := data.At(name)
	if receipt == nil || has(data, other) || receipt.Text("operation") != done || receipt.Text("relativePath") != call.Body.Text("relativePath") {
		return false
	}
	// A look has nothing to compare the preimage with.
	if kind != "" && (has(receipt, "beforeSHA256") != has(call.Body, "expectedSHA256") || receipt.Text("beforeSHA256") != call.Body.Text("expectedSHA256")) {
		return false
	}
	if done == "remove" {
		return true
	}
	count := number(receipt, "replacements")
	if outcome.Decimal(receipt.Text("bytes")) > 8<<20 {
		return false
	}
	if done == "write" {
		if count != 0 {
			return false
		}
	} else if count < 1 || count > 256 || !has(receipt, "beforeSHA256") {
		return false
	}
	switch kind {
	case "write":
		content := call.Body.Text("content")
		return outcome.Decimal(receipt.Text("bytes")) == uint64(len(content)) && receipt.Text("afterSHA256") == digest.Of([]byte(content))
	case "edit":
		return count == uint64(len(call.Body.List("edits")))
	}
	return true
}
