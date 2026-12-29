package request

import (
	"cmp"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Effect pairs the original desktop command with the one change it requests.
type Effect struct {
	// Command is the command as JSON text, as the desktop parsed it: the digests of
	// a stop are taken over it.
	Command string
	Change  *authority.Change
	Add     *authority.Addition
	Verify  *authority.Verification
	Codex   *settings.CodexChoice
}

// Validate checks the same evidence at admission and after engine loss.
func (asked Effect) Validate() (*document.Object, bool) {
	parsed, err := document.Decode([]byte(asked.Command))
	command, object := parsed.(*document.Object)
	if err != nil || !object {
		return nil, false
	}
	given := 0
	for _, present := range []bool{asked.Change != nil, asked.Add != nil, asked.Verify != nil, asked.Codex != nil} {
		if present {
			given++
		}
	}
	kind := admission.Command(command.Text("kind"))
	switch {
	case given != 1:
		return nil, false
	case asked.Add != nil:
		return command, kind == admission.AddFolder && approves(command, *asked.Add)
	case asked.Verify != nil:
		return command, kind == admission.VerifyFolder && verifies(command, *asked.Verify)
	case asked.Codex != nil:
		return command, chosen(command, kind, asked.Codex)
	default:
		return command, admission.Applies(kind, asked.Change.Kind) && agrees(command, asked.Change)
	}
}

// approves reports an approval of the folder and the right that the command names:
// its pending pick or, where it names none, what was picked just now.
func approves(command *document.Object, asked authority.Addition) bool {
	_, pending := command.Member("selectionId")
	if pending != (asked.SelectionID != "") || pending == (asked.Picked != nil) {
		return false
	}
	access, supplied := command.Member("access")
	if supplied && access != "read" && access != "write" {
		return false
	}
	return command.Text("selectionId") == asked.SelectionID && right(command.Text("access")) == right(string(asked.Access))
}

// right is the access an approval gives: reading, where none is named.
func right(access string) string { return cmp.Or(access, string(authority.ReadAccess)) }

// verifies reports a verification of the folder that the command names, over the
// revision it names and no other. A command that confirms a saved mark is none:
// that check is the resume's own.
func verifies(command *document.Object, asked authority.Verification) bool {
	_, confirms := command.Member("confirms")
	if id, present := command.Member("checkId"); present && id != asked.CheckID {
		return false
	}
	_, narrowed := command.Member("expectedRevision")
	if confirms || asked.Confirms != nil || narrowed != (asked.Revision != nil) {
		return false
	}
	if narrowed && (*asked.Revision == 0 || command.Get("expectedRevision") != float64(*asked.Revision)) {
		return false
	}
	return asked.WorkspaceID != "" && command.Text("workspaceId") == asked.WorkspaceID && command.Text("checkId") == asked.CheckID
}

// agrees reports a change that gives what the command names: the folder and the
// right over it.
func agrees(command *document.Object, asked *authority.Change) bool {
	parsed, err := document.Decode(asked.Input)
	change, object := parsed.(*document.Object)
	if err != nil || !object {
		return false
	}
	for _, member := range []string{"workspaceId", "access", "commands", "filePolicy", "approved"} {
		value, present := command.Member(member)
		input, supplied := change.Member(member)
		if present != supplied || !document.Same(value, input) {
			return false
		}
	}
	switch asked.Kind {
	case "commands":
		return slices.Contains([]string{"none", "verification", "workspace"}, change.Text("commands"))
	case "history":
		_, ok := change.Get("approved").(bool)
		return ok && change.Text("workspaceId") != ""
	case "access":
		return change.Text("workspaceId") != "" && slices.Contains([]string{"read", "write"}, change.Text("access"))
	case "remove", "exclude":
		return change.Text("workspaceId") != ""
	case "policy":
		// The member comparison above requires the same value on both sides.
		policy, present := change.Get("filePolicy").(string)
		return present && authority.FilePolicy(policy).Valid()
	}
	return true
}

func chosen(command *document.Object, kind admission.Command, choice *settings.CodexChoice) bool {
	named, offered := choice.Path != "", choice.Expected != nil
	_, supplied := command.Member("path")
	switch kind {
	case admission.VerifyCodex:
		return !supplied && !named && !offered
	case admission.SelectCodex:
		return !supplied && named && !offered
	case admission.SelectOffered:
		return named && offered && choice.Path == command.Text("path") &&
			choice.Expected.ExecutablePath != "" && choice.Expected.ExecutableSHA256 != ""
	}
	return false
}
