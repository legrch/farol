package outcome

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
)

// Failure is what is known of a call whose answer is not ok.
type Failure struct {
	Status string
	Code   string
	// Write is what a command start asked for.
	Write bool
	// Recorded says that the answer carries what Farol holds.
	Recorded bool
	// Resent says that the operation ID may already have had its effect.
	Resent bool
	// Reason is why the system refused a command.
	Reason string
}

// stopping is the code of a call that a stopping connection cut or refused.
const stopping = "COMPUTER_MCP_STOPPING"

// Failed says in words what is known to have happened, and the one next step.
// The words are fixed: no path, ID or name goes into them.
func Failed(tool string, kind catalogue.Kind, f Failure) string {
	why := cause(tool, f)
	// A stop is said first: it holds whatever the step is.
	first, after := "", why
	if f.Code == stopping {
		first, after = why, ""
	}
	if kind == catalogue.Read {
		return unread(tool, f, why, first, after)
	}
	if f.Status == "unknown" {
		if _, ok := link[f.Code]; !ok {
			after = ""
		}
		return join(first, maybe[kind], after)
	}
	// The record under this ID is the next step, and it says the rest.
	if f.Code == "COMPUTER_MUTATION_OPERATION_CONFLICT" || f.Code == "TASK_OPERATION_IN_PROGRESS" {
		return why
	}
	state, earlier, next := not[kind], "", retry(kind, f.Code, why)
	if tool == "coding_task_stop" {
		state = stopRefused
	}
	if f.Resent {
		earlier = before[kind]
	}
	// A stopping Farol takes no new attempt.
	if first != "" {
		next = ""
	}
	return join(first, state, earlier, after, next)
}

// unread is Failed for a tool that only reads.
func unread(tool string, f Failure, why, first, after string) string {
	if tool == "computer_mutation_read" && f.Recorded {
		if f.Status == "unknown" {
			return "Farol does not know whether that change was made: do not send it again. Read the file and compare."
		}
		return join("That change was not made.", after, retry(catalogue.Change, f.Code, why))
	}
	// The check of the connection may be counted by the call that looks.
	if tool == "computer_connection_status" && (f.Status == "unknown" || f.Status == "unavailable") {
		return join(first, "No result came back. The owner's connection check may have been counted; calling it again is safe.", after)
	}
	nothing, state, never := "", "", ""
	back, looks := readsBack[tool]
	if looks {
		nothing = "This says nothing about " + back.subject + "."
	}
	switch {
	case f.Status == "unknown":
		state, never = "No result came back. This read changes nothing: calling it again is safe.", back.never
	case f.Status == "unavailable":
		state = "Nothing was read or changed: calling it again is safe."
	case f.Status == "unsupported":
		state = "Nothing was read: do not repeat it."
	case why == "":
		state = "Farol refused this read: do not repeat it as it is, tell the owner the code."
	}
	return join(first, nothing, state, after, never)
}

// retry is the sentence about a new attempt, where the cause leaves one.
func retry(kind catalogue.Kind, code, why string) string {
	next := again[kind]
	if next == "" || why != causes[code] {
		return next
	}
	switch {
	case code == "WORKSPACE_METADATA_NOT_KEPT" || code == "PROCESS_FILESYSTEM_UNSUPPORTED":
		return ""
	case slices.Contains(strings.Fields(denied), code):
		return "After they change it, use a new operationId."
	}
	return next
}

// cause is why, in words; empty for a code that has none.
func cause(tool string, f Failure) string {
	if words, ok := ofReason[f.Reason]; ok && f.Code == "PROCESS_NATIVE_REFUSED" {
		return words
	}
	// What Go answers to write=true in a Read only workspace.
	if tool == "computer_shell_start" && f.Write && (f.Code == "AUTHORITY_PATH_DENIED" || f.Code == "AUTHORITY_MUTATION_OWNERSHIP_DENIED") {
		return "Farol refused writing here. If the workspace is Read only, use write=false, or ask the owner to set its Access to Read & write in Setup → Workspaces."
	}
	if words, ok := ofTool[tool+" "+f.Code]; ok {
		return words
	}
	if words, ok := causes[f.Code]; ok {
		return words
	}
	return link[f.Code]
}

func join(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " ")
}

func words(rows [][2]string) map[string]string {
	table := map[string]string{}
	for _, row := range rows {
		for _, code := range strings.Fields(row[0]) {
			table[code] = row[1]
		}
	}
	return table
}
