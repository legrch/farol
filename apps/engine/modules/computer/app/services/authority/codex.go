package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// choose has the Codex of one command checked and saves what was found under
// Change. The program runs before anything is held, so that no other change waits
// for it. What the command may do is therefore looked at twice: before the program
// runs, and as every change is once it ended.
func (s *Service) choose(ctx context.Context, command ApplyCommand, result *ApplyResult) error {
	refuse := func(code string) error {
		result.Status, result.Code = Refused, code
		return nil
	}
	parsed, read := request.Effect(command).Validate()
	if !read {
		return refuse(codeInput)
	}
	kind := admission.Command(parsed.Text("kind"))
	if s.deps.Records == nil {
		return refuse(codeUnavailable)
	}
	if s.deps.Desktop.Facts().Closed {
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
	if checked.Refused != "" {
		return refuse(checked.Refused)
	}
	// Farol may have begun to quit meanwhile: then nothing is told or saved.
	if s.deps.Desktop.Facts().Closed {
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
	writer := Writer{Authority: s, Apply: checked.Apply, Announce: checked.Announce}
	// The record of a failure is not the owner's write; see Apply.
	if checked.Found != nil {
		writer = writer.byOwner()
	}
	if err := writer.admitted(ctx, ChangeCommand{Command: parsed}, result); err != nil {
		return err
	}
	if result.Status == Done {
		result.Found = checked.Found
	}
	return nil
}
