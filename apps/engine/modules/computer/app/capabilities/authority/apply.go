package authority

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ApplyCommand is one command of the computer's owner as the desktop asks it, with
// the one change it makes: exactly one of Change, Add, Verify and Codex.
type ApplyCommand request.Effect

// ApplyResult is its answer. What the owner of the folders adds is absent where it
// was not asked.
type ApplyResult struct {
	Status Status
	Code   string
	// ConnectorStopped and SettingsStopped are those of a ChangeResult.
	ConnectorStopped bool
	SettingsStopped  bool
	capabilityport.Held
	// WorkspaceID names a folder that was added.
	WorkspaceID string
	Revision    uint64
	Verified    *connector.AuthorityVerified
	// Found is what a check of a Codex proved, once that is saved, and Failed why it
	// proved nothing, whatever became of the record of that.
	Found  *settings.Checked
	Failed domain.CodexCode
}

// Apply reads one command of the owner and makes its change under Change.
func (s *Capability) Apply(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	result := &ApplyResult{}
	if cmd.Codex != nil {
		return result, s.choose(ctx, cmd, result)
	}
	writer, change, read := s.read(ctx, cmd, result)
	if !read {
		result.Status, result.Code = Refused, codeInput
		return result, nil
	}
	// A desktop that quits, or has not said what it knows, admits no command.
	if s.deps.Desktop.Facts().Closed {
		result.Status, result.Code = Refused, codeTransition
		return result, nil
	}
	// The change itself is the owner's write: what such a write takes away is
	// marked until it is saved, and only such a write ends what is marked. A check
	// of a folder also writes when it fails and before it has succeeded, so it is no
	// such write.
	if cmd.Verify == nil {
		writer = writer.byOwner()
	}
	return result, writer.admitted(ctx, change, result)
}

// choose has the Codex of one command checked and saves what was found under
// Change. The program runs before anything is held, so that no other change waits
// for it. What the command may do is therefore looked at twice: before the program
// runs, and as every change is once it ended.
func (s *Capability) choose(ctx context.Context, cmd ApplyCommand, result *ApplyResult) error {
	refuse := func(code string) error {
		result.Status, result.Code = Refused, code
		return nil
	}
	parsed, read := request.Effect(cmd).Validate()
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
	checked, err := s.deps.Codex.Check(ctx, *cmd.Codex)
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
	writer := Writer{
		Authority: s,
		Apply:     checked.Apply,
		Announce:  checked.Announce,
	}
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

// admitted makes the change of one command and answers it.
func (w Writer) admitted(ctx context.Context, cmd ChangeCommand, result *ApplyResult) error {
	w.Authority.deps.Connection.Commanded(ctx, capabilityport.CommandedParams{Answered: false})
	defer w.Authority.deps.Connection.Commanded(ctx, capabilityport.CommandedParams{Answered: true})
	changed, err := w.Change(ctx, cmd)
	if err != nil {
		return err
	}
	result.Status, result.Code, result.Held = changed.Status, changed.Code, changed.Held
	result.ConnectorStopped, result.SettingsStopped = changed.ConnectorStopped, changed.SettingsStopped
	return nil
}

// read reads one command; false where it is none. A command names what is admitted
// and recorded in the stop's journal, and the change beside it what is then
// written, so both have to say the same. The owner of the folders fills result.
func (s *Capability) read(ctx context.Context, cmd ApplyCommand, result *ApplyResult) (Writer, ChangeCommand, bool) {
	command, ok := request.Effect(cmd).Validate()
	if !ok {
		return Writer{}, ChangeCommand{}, false
	}
	writer := Writer{Authority: s}
	out := ChangeCommand{Command: command}
	switch {
	case cmd.Add != nil:
		writer.Apply = s.add(*cmd.Add, result)
	case cmd.Verify != nil:
		writer.Apply = s.verify(*cmd.Verify, result)
	default:
		change := *cmd.Change
		// The guide already classified its steps. For a direct command the
		// displayed choice selects a writer, never permission to increase.
		if change.Kind == "commands" && !change.ReduceOnly && change.Generation == nil && s.deps.Records != nil {
			saved := s.deps.Records.Current(ctx)
			change.ReduceOnly = admission.WithdrawsCommands(command.Text("commands"), saved.Text("computer.commands"))
		}
		out.reduceCommands = change.ReduceOnly
		owned, err := request.Owned(change, s.deps.BuildID)
		if err != nil {
			return Writer{}, ChangeCommand{}, false
		}
		writer.Apply = s.recording(owned)
		writer.Announce = func(ctx context.Context) func(bool) string { return s.deps.Records.Announce(ctx, owned) }
	}
	return writer, out, true
}

// recording makes one change of the settings once it is admitted.
func (s *Capability) recording(change request.Change) func(context.Context) (connector.Recorded, error) {
	return func(ctx context.Context) (connector.Recorded, error) {
		return s.deps.Records.Record(ctx, change), nil
	}
}

func (s *Capability) add(asked authority.Addition, result *ApplyResult) func(context.Context) (connector.Recorded, error) {
	return func(ctx context.Context) (connector.Recorded, error) {
		added, err := s.deps.Folders.Add(ctx, capabilityport.AddParams{
			Facts:    s.folderFacts(false),
			Addition: asked,
		})
		if err != nil {
			return connector.Recorded{}, err
		}
		result.WorkspaceID, result.Revision = added.WorkspaceID, added.Revision
		return added.Recorded, nil
	}
}

func (s *Capability) verify(asked authority.Verification, result *ApplyResult) func(context.Context) (connector.Recorded, error) {
	return func(ctx context.Context) (connector.Recorded, error) {
		// This change has no slot of its own: whoever holds it works beside it.
		verified, err := s.deps.Folders.Verify(ctx, capabilityport.FolderVerifyParams{
			Facts:        s.folderFacts(s.deps.Slot.Busy()),
			Verification: asked,
		})
		if err != nil {
			return connector.Recorded{}, err
		}
		result.Verified = &verified
		return verified.Recorded, nil
	}
}
