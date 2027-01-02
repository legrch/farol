// Package outcome is what the caller of a tool is told of its answer beyond its
// data: what is known to have happened, where an answer stops short, and the
// next step. It is added beside what the engine said, never in its place, and
// read by the model on every call.
package outcome

import (
	"slices"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Explain adds the message to an answer that has none yet. write is what a
// command start asked for; resent says that the operation ID may already have
// had its effect.
func Explain(tool string, kind catalogue.Kind, answer *document.Object, write, resent bool) *document.Object {
	if _, said := answer.Member("message"); said {
		return answer
	}
	status := answer.Text("status")
	data, held := answer.At("data"), answer.At("data") != nil
	var notes []string
	switch {
	case tool == "computer_shell_read" && held:
		// What a command wrote is told with its state, whatever that state is.
		data, notes = command(data)
		answer = answer.With("data", data)
	case status != "ok":
		notes = []string{Failed(tool, kind, Failure{
			Status:   status,
			Code:     answer.Text("code"),
			Write:    write,
			Recorded: held,
			Resent:   resent,
			Reason:   answer.Text("nativeRefusalReason"),
		})}
	case held:
		notes = limits(tool, data)
	}
	if message := join(notes...); message != "" {
		answer = answer.With("message", message)
	}
	return answer
}

// echoed is what an answer was matched to its own call by. No tool takes any of
// it, and it is most of a small answer.
var echoed = []string{
	"ownerId", "sessionId", "taskId", "taskEpoch", "participantId", "turnId",
	"generation", "callId", "execution", "computerGeneration", "origin",
}

// WithoutEcho is an answer about a workspace or a command as it goes to the
// caller.
func WithoutEcho(answer *document.Object) *document.Object {
	data := answer.At("data")
	if data == nil {
		return answer
	}
	for _, name := range echoed {
		data = data.Without(name)
	}
	return answer.With("data", data)
}

// ReadOnly is what a change is told that was refused because its workspace is
// Read only: the one refusal with a remedy that the owner has at hand.
func ReadOnly(workspace string, removal, resent bool) string {
	effect, earlier := "wrote", ""
	if removal {
		effect = "removed"
	}
	if resent {
		earlier = " " + before[catalogue.Change]
	}
	return "This call " + effect + " nothing." + earlier + " Workspace " + workspace +
		" is Read only. If writing is needed, the owner can enable Setup → Workspaces → " + workspace +
		" → Access → Read & write. Do not repeat this operation; after the owner changes access, use a new operationId."
}

// limits is where an ok answer stops short of what it may be taken for.
func limits(tool string, data *document.Object) []string {
	var notes []string
	note := func(when bool, words string) {
		if when {
			notes = append(notes, words)
		}
	}
	switch tool {
	case "computer_workspace_read":
		note(true, piece(data))
	case "computer_workspace_search":
		note(true, searched(data))
	case "computer_workspace_list":
		note(data.Flag("truncated"), "Partial: the folder holds more than is listed here. List a subfolder, search it for text, or find a name with a command.")
		if passed, one := leftOut(data); passed != "" {
			// A listing that stopped at its bound did not look at the rest.
			if data.Flag("truncated") {
				passed = "At least " + passed
			}
			if one {
				note(true, passed+" is not shown.")
			} else {
				note(true, passed+" are not shown.")
			}
		}
	case "computer_workspace_bootstrap":
		complete, said := data.Member("complete")
		note(said && complete == false, "Partial: not all instructions that apply are here; what is missing is named.")
	case "computer_shell_start":
		note(true, "Started, which is not finished: read it with computer_shell_read by this operationId and handle.")
	case "computer_shell_cancel":
		if data.Text("status") == "already_terminal" {
			note(true, "The command had already ended, so nothing was cancelled: read its result with computer_shell_read.")
		} else {
			note(true, "The cancel was taken, which does not show that the command ended: read it with computer_shell_read.")
		}
	}
	if !strings.HasPrefix(tool, "coding_") {
		return notes
	}
	stored := func(at *document.Object) bool {
		observed, said := at.Member("observed")
		return said && observed == false
	}
	note(stored(data) || stored(data.At("result")), "This is the state Farol stored last, not one seen just now.")
	_, unread := data.Member("resultUnavailable")
	note(unread, "The result text was not read; the status beside it holds, and calling again is safe.")
	_, none := data.Member("reason")
	note(tool == "coding_project_list" && none, "No coding project is available for a new agent now, so do not call this again to wait for one. If an agent you started earlier has no known outcome, read it with coding_task_operation_read and do not repeat its work. Otherwise do the work with the file and command tools.")
	_, more := data.Member("next")
	note(tool == "coding_task_list" && more, "Partial: more tasks follow: pass next as cursor.")
	note(tool == "coding_task_stop" && !data.Flag("ended"), "The stop was requested, not confirmed: read coding_task_status until the lifecycle ends.")
	note(tool == "coding_task_operation_read" && data.Text("receipt.state") == "outcome_unknown",
		"What became of this request is not known: do not send it again. The owner can look in the provider's own app.")
	return notes
}

func piece(data *document.Object) string {
	page := data.At("page")
	if page == nil {
		return ""
	}
	offset, size, next := page.Text("offset"), page.Text("size"), page.Text("nextOffset")
	switch {
	case next != "":
		return "Partial: bytes " + offset + " to " + next + " of " + size + ". Read on with offset " + next + "."
	case offset == "0":
		return ""
	case data.Text("text") != "":
		return "Partial: this piece starts at byte " + offset + " and runs to the end."
	}
	return "Nothing at this offset: the file has " + size + " bytes."
}

// kinds is what a listing or a search met and left out. Names are not given:
// the read rules do not open a link or a second name of a file.
var kinds = [][3]string{
	{"links", "link", "links"},
	{"hardLinks", "hard-linked file", "hard-linked files"},
	{"special", "special file", "special files"},
	{"unnamed", "entry with a name Farol does not take", "entries with names Farol does not take"},
	{"tooLarge", "file over 8 MiB", "files over 8 MiB"},
	{"notText", "file that is not UTF-8 text", "files that are not UTF-8 text"},
}

// leftOut is that in words, and whether it is one thing only.
func leftOut(data *document.Object) (words string, one bool) {
	var parts []string
	var last uint64
	for _, kind := range kinds {
		count := data.Count("unshown." + kind[0])
		if count == 0 {
			continue
		}
		last = count
		name := kind[2]
		if count == 1 {
			name = kind[1]
		}
		parts = append(parts, strconv.FormatUint(count, 10)+" "+name)
	}
	if len(parts) < 2 {
		return strings.Join(parts, ""), last == 1
	}
	end := len(parts) - 1
	return strings.Join(slices.Clone(parts[:end]), ", ") + " and " + parts[end], false
}

func searched(data *document.Object) string {
	lines, files := data.Flag("resultLimited"), data.Flag("scanLimited")
	var notes []string
	if lines {
		notes = append(notes, "Partial: more lines match than are shown. Narrow the pattern or relativePath.")
	}
	if files {
		if data.Flag("unshown.stoppedEarly") {
			notes = append(notes, "Partial: the search stopped at its time or size limit before every file. Search a smaller folder.")
		} else {
			notes = append(notes, "Partial: not every file was searched. Search a smaller folder; a file over 8 MiB is never searched.")
		}
	}
	if passed, _ := leftOut(data); passed != "" {
		// A search that hit any bound may not have met everything there is to
		// count.
		if lines || files {
			passed = "at least " + passed
		}
		notes = append(notes, "Not searched: "+passed+".")
	}
	return join(append(notes, "A folder search skips files .gitignore excludes, binary and non-UTF-8 files, links and excluded paths.")...)
}

// CommandsUnavailable explains a launch refusal without echoing any native text.
func CommandsUnavailable(reason string) string {
	const start = "Commands are on but unavailable right now because "
	switch domain.ParseNativeRefusalReason(reason) {
	case domain.RefusalExecutableIntegrity:
		return start + "Farol could not verify the system or the files it needs to run commands."
	case domain.RefusalDirectoryPolicy, domain.RefusalFilesystemPolicy:
		return start + "Farol could not verify the folder where it is installed."
	case domain.RefusalRuntimeIntegrity:
		return start + "Farol could not verify the tools it needs to run commands."
	case domain.RefusalAdmissionPolicy:
		return start + "this profile does not support running commands."
	case domain.RefusalConfinementPolicy:
		return start + "Farol could not confirm that commands would stay within the approved limits."
	default:
		return start + "Farol could not complete its safety checks."
	}
}
