package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// codeUnconfigured answers a check of the saved Codex where none is saved.
const codeUnconfigured = "CODEX_HOST_NOT_CONFIGURED"

// choose has the Codex of one command checked and saves what was found under
// Change. The program runs before anything is held, so that no other change waits
// for it. What the command may do is therefore looked at twice: before the program
// runs, and as every change is once it ended.
func (s *Service) choose(ctx context.Context, command ApplyCommand, result *ApplyResult) error {
	refuse := func(code string) error {
		result.Status, result.Code = Refused, code
		return nil
	}
	parsed, kind, read := chosen(command)
	if !read {
		return refuse(codeInput)
	}
	if s.deps.Records == nil {
		return refuse(codeUnavailable)
	}
	if s.deps.Desktop.Closed() {
		return refuse(codeTransition)
	}
	rule, _ := admission.Of(kind)
	if code := rule.Refusal(s.facts()); code != "" && !(code == admission.ConnectorStop && s.changing()) {
		return refuse(code)
	}
	checked, err := s.deps.Codex.Check(ctx, *command.Codex)
	if err != nil {
		return err
	}
	if checked.Unconfigured {
		return refuse(codeUnconfigured)
	}
	// Farol may have begun to quit meanwhile: then nothing is told or saved.
	if s.deps.Desktop.Closed() {
		return refuse(codeTransition)
	}
	checked.Report(ctx)
	result.Failed = checked.Failed
	// A failed check of a Codex that is not the saved one says nothing about it. It
	// is no change to admit or to stop anything for.
	if checked.Apply == nil || checked.Unchanged != nil && checked.Unchanged(ctx) {
		result.Status = Done
		return nil
	}
	change := ChangeCommand{Command: parsed, Apply: checked.Apply, Announce: checked.Announce}
	// The record of a failure is not the owner's write; see Apply.
	if checked.Found != nil {
		change = s.byOwner(change)
	}
	if err := s.admitted(ctx, change, result); err != nil {
		return err
	}
	if result.Status == Done {
		result.Found = checked.Found
	}
	return nil
}

// chosen reads one command that has a Codex checked; false where it is none. A pick
// names its file, one that a search offered also names what that read there, and a
// check of the saved one names nothing.
func chosen(asked ApplyCommand) (*document.Object, admission.Command, bool) {
	parsed, err := document.Decode([]byte(asked.Command))
	command, object := parsed.(*document.Object)
	if err != nil || !object || asked.Change != nil || asked.Add != nil || asked.Verify != nil {
		return nil, "", false
	}
	kind, choice := admission.Command(command.Text("kind")), asked.Codex
	named, offered := choice.Path != "", choice.Expected != nil
	switch kind {
	case admission.VerifyCodex:
		return command, kind, !named && !offered
	case admission.SelectCodex:
		return command, kind, named && !offered
	case admission.SelectOffered:
		return command, kind, named && offered && choice.Path == command.Text("path") &&
			choice.Expected.ExecutablePath != "" && choice.Expected.ExecutableSHA256 != ""
	}
	return nil, "", false
}
