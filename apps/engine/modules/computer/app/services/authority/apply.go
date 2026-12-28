package authority

import (
	"cmp"
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ApplyCommand is one command of the computer's owner as the desktop asks it, with
// the one change it makes: exactly one of Change, Add, Verify and Codex.
type ApplyCommand struct {
	// Command is the command as JSON text, as the desktop parsed it: the digests of
	// a stop are taken over it.
	Command string
	Change  *capability.AuthorityChange
	Add     *capability.AuthorityAddition
	Verify  *capability.AuthorityVerification
	Codex   *capability.CodexChoice
}

// ApplyResult is its answer. What the owner of the folders adds is absent where it
// was not asked.
type ApplyResult struct {
	Status Status
	Code   string
	// ConnectorStopped and SettingsStopped are those of a ChangeResult.
	ConnectorStopped, SettingsStopped bool
	Held
	// WorkspaceID names a folder that was added.
	WorkspaceID string
	Verified    *capability.AuthorityVerified
	// Found is what a check of a Codex proved, once that is saved, and Failed why it
	// proved nothing, whatever became of the record of that.
	Found  *domain.Checked
	Failed domain.CodexCode
}

// Apply reads one command of the owner and makes its change under Change.
func (s *Service) Apply(ctx context.Context, command ApplyCommand) (*ApplyResult, error) {
	result := &ApplyResult{}
	if command.Codex != nil {
		return result, s.choose(ctx, command, result)
	}
	change, read := s.read(command, result)
	if !read {
		result.Status, result.Code = Refused, codeInput
		return result, nil
	}
	// A desktop that quits, or has not said what it knows, admits no command.
	if s.deps.Desktop.Closed() {
		result.Status, result.Code = Refused, codeTransition
		return result, nil
	}
	// The change itself is the owner's write: what such a write takes away is
	// marked until it is saved, and only such a write ends what is marked. A check
	// of a folder also writes when it fails and before it has succeeded, so it is no
	// such write.
	if command.Verify == nil {
		change = s.byOwner(change)
	}
	return result, s.admitted(ctx, change, result)
}

// admitted makes the change of one command and answers it.
func (s *Service) admitted(ctx context.Context, change ChangeCommand, result *ApplyResult) error {
	s.deps.Commanded(ctx, false)
	defer s.deps.Commanded(ctx, true)
	changed, err := s.Change(ctx, change)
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
func (s *Service) read(asked ApplyCommand, result *ApplyResult) (ChangeCommand, bool) {
	none := ChangeCommand{}
	parsed, err := document.Decode([]byte(asked.Command))
	command, object := parsed.(*document.Object)
	if err != nil || !object {
		return none, false
	}
	kind := admission.Command(command.Text("kind"))
	given := 0
	for _, present := range []bool{asked.Change != nil, asked.Add != nil, asked.Verify != nil} {
		if present {
			given++
		}
	}
	out := ChangeCommand{Command: command}
	switch {
	case given != 1:
		return none, false
	case asked.Add != nil:
		if kind != admission.AddFolder || !approves(command, *asked.Add) {
			return none, false
		}
		out.Apply = s.add(*asked.Add, result)
	case asked.Verify != nil:
		if kind != admission.VerifyFolder || !verifies(command, *asked.Verify) {
			return none, false
		}
		out.Apply = s.verify(*asked.Verify, result)
	default:
		if !admission.Applies(kind, asked.Change.Kind) || !agrees(command, asked.Change.Input) {
			return none, false
		}
		out.Apply, err = s.deps.Changes.Applied(*asked.Change)
		if err != nil {
			return none, false
		}
		out.Announce = s.deps.Changes.Announced(*asked.Change)
	}
	return out, true
}

// approves reports an approval of the folder and the right that the command names:
// its pending pick or, where it names none, what was picked just now.
func approves(command *document.Object, asked capability.AuthorityAddition) bool {
	_, pending := command.Member("selectionId")
	if pending != (asked.SelectionID != "") || pending == (asked.Picked != nil) {
		return false
	}
	return command.Text("selectionId") == asked.SelectionID && right(command.Text("access")) == right(string(asked.Access))
}

// right is the access an approval gives: reading, where none is named.
func right(access string) string { return cmp.Or(access, string(authority.ReadAccess)) }

// verifies reports a verification of the folder that the command names, over the
// revision it names and no other. A command that confirms a saved mark is none:
// that check is the resume's own.
func verifies(command *document.Object, asked capability.AuthorityVerification) bool {
	_, confirms := command.Member("confirms")
	_, narrowed := command.Member("expectedRevision")
	if confirms || asked.Confirms != nil || narrowed != (asked.Revision != nil) {
		return false
	}
	if narrowed && (*asked.Revision == 0 || command.Count("expectedRevision") != *asked.Revision) {
		return false
	}
	return command.Text("workspaceId") == asked.WorkspaceID && command.Text("checkId") == asked.CheckID
}

// agrees reports a change that gives what the command names: the folder and the
// right over it.
func agrees(command *document.Object, input []byte) bool {
	parsed, err := document.Decode(input)
	change, object := parsed.(*document.Object)
	if err != nil || !object {
		return false
	}
	for _, member := range []string{"workspaceId", "access", "commands", "filePolicy"} {
		if command.Text(member) != change.Text(member) {
			return false
		}
	}
	return command.Flag("approved") == change.Flag("approved")
}

func (s *Service) add(asked capability.AuthorityAddition, result *ApplyResult) func(context.Context) (capability.Recorded, error) {
	return func(ctx context.Context) (capability.Recorded, error) {
		added, err := s.deps.Folders.Add(ctx, s.folderFacts(false), asked)
		if err != nil {
			return capability.Recorded{}, err
		}
		result.WorkspaceID = added.WorkspaceID
		return added.Recorded, nil
	}
}

func (s *Service) verify(asked capability.AuthorityVerification, result *ApplyResult) func(context.Context) (capability.Recorded, error) {
	return func(ctx context.Context) (capability.Recorded, error) {
		// This change has no slot of its own: whoever holds it works beside it.
		verified, err := s.deps.Folders.Verify(ctx, s.folderFacts(s.deps.Connector.Busy()), asked)
		if err != nil {
			return capability.Recorded{}, err
		}
		result.Verified = &verified
		return verified.Recorded, nil
	}
}

// folderFacts is the desktop's admissions as the folders' owner asks them, now that
// the change is made.
func (s *Service) folderFacts(connecting bool) capability.AuthorityFacts {
	held := s.deps.Desktop.Facts()
	return capability.AuthorityFacts{Connecting: connecting, Closed: held.Closed, Editing: held.Editing}
}

// byOwner has the change announced and made as the owner's write.
func (s *Service) byOwner(change ChangeCommand) ChangeCommand {
	apply, announce, mark := change.Apply, change.Announce, s.deps.Changes.ByOwner
	change.Apply = func(ctx context.Context) (capability.Recorded, error) { return apply(mark(ctx)) }
	if announce != nil {
		change.Announce = func(ctx context.Context) func(bool) string { return announce(mark(ctx)) }
	}
	return change
}
