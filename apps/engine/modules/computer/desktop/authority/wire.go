package authority

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	folder "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Owner is the owner of a change of the authority as the desktop reaches it.
type Owner interface {
	Change(context.Context, service.ChangeCommand) (*service.ChangeResult, error)
	Hold(context.Context, service.HoldCommand) (*service.HoldResult, error)
}

// Folders is the owner of the folders for the two commands it makes itself.
type Folders interface {
	Add(context.Context, folder.AddCommand) (*folder.AddResult, error)
	Verify(context.Context, folder.VerifyCommand) (*folder.VerifyResult, error)
}

// Calls is the desktop route of a change of the Computer's authority: the change
// itself, and the hold and the release of the work that excludes one. A change
// and a hold carry the settings as they then stand.
type Calls struct {
	Authority Owner
	Folders   Folders
	// Settings reads one change of the settings document. Its error is an input
	// that is none.
	Settings func(wire.SettingsDocumentChange) (func(context.Context) (capability.Recorded, error), error)
	// Announced tells the owner of the settings of such a change before it is
	// made, and of one that is then not made. It may be absent.
	Announced func(wire.SettingsDocumentChange) func(context.Context) (unmade func(refused bool) (code string))
	// Unchanged reports a change that would leave the settings as they are shown.
	Unchanged func(context.Context, wire.SettingsDocumentChange) bool
	// Desktop is what only the desktop knows, and Slot the connector's one task.
	Desktop interface {
		capability.ResumeDesktop
		// QuietForUpdate holds every task, edit and change of the connector off
		// until release, and every new command; false where one of them or a
		// configuration request is under way, or where that is not known. It never
		// waits.
		QuietForUpdate() (release func(), ok bool)
	}
	Slot interface {
		capability.CheckSlot
		Busy() bool
	}
	// Running reports a command of the connector that runs on after its start was
	// answered, or whose end is not known.
	Running func() bool
	// Commanded is told as a change begins, and as it was answered.
	Commanded func(ctx context.Context, answered bool)
	Holds     *Holds
	// HandedOff says whether a handed-off task is unfinished: none, some or
	// unknown. An update is told it with its hold.
	HandedOff func() string
	// NewID names a hold.
	NewID func() string
	// State is the settings document as its owner now shows it.
	State func(context.Context) (wire.SettingsDocumentState, error)
	// Claim consumes an effect's operation ID before the effect.
	Claim func(string) error
}

const (
	// codeRepeated answers an operation ID already consumed: what that operation
	// did is not known here.
	codeRepeated   = "computer_authority_repeated"
	codeInput      = "SETTINGS_INPUT_INVALID"
	codeTransition = "AUTHORITY_CHANGE_IN_PROGRESS"
	// codeWork refuses an update over work that is under way.
	codeWork = "UPDATE_WORK_PENDING"
)

var names = map[capability.RecordStatus]string{
	capability.RecordDone: "done", capability.RecordRefused: "refused", capability.RecordUnknown: "unknown",
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// asked is one change as it was read: the command for the owner of the
// authority, and what its answer carries beside the owner's.
type asked struct {
	command service.ChangeCommand
	// answer is filled by the owner of the folders.
	answer wire.ComputerAuthorityChanged
}

// read reads one change; false where the request is none. A command names what
// is admitted and recorded in the stop's journal, and the change beside it what
// is then written, so both have to say the same.
func (c Calls) read(body wire.ComputerAuthorityChange) (*asked, bool) {
	parsed, err := document.Decode([]byte(body.Command))
	command, object := parsed.(*document.Object)
	if err != nil || !object {
		return nil, false
	}
	kind := admission.Command(command.Text("kind"))
	given := 0
	for _, present := range []bool{body.Change != nil, body.Add != nil, body.Verify != nil} {
		if present {
			given++
		}
	}
	out := &asked{command: service.ChangeCommand{Command: command}}
	switch {
	case given != 1:
		return nil, false
	case body.Add != nil:
		if kind != admission.AddFolder || !same(command, "access", value(body.Add.Access)) {
			return nil, false
		}
		out.command.Apply = c.add(*body.Add, out)
	case body.Verify != nil:
		if kind != admission.VerifyFolder || command.Text("workspaceId") != body.Verify.WorkspaceId {
			return nil, false
		}
		apply, read := c.verify(*body.Verify, out)
		if !read {
			return nil, false
		}
		out.command.Apply = apply
	default:
		if !admission.Applies(kind, body.Change.Kind) || !agrees(command, body.Change.Input) {
			return nil, false
		}
		out.command.Apply, err = c.Settings(*body.Change)
		if err != nil {
			return nil, false
		}
		if c.Announced != nil {
			out.command.Announce = c.Announced(*body.Change)
		}
	}
	return out, true
}

// same reports a member the command does not carry, or carries with that value.
func same(command *document.Object, member, value string) bool {
	_, carried := command.Get(member).(string)
	return !carried || command.Text(member) == value
}

// agrees reports a change that gives what the command names: the folder and the
// right over it.
func agrees(command *document.Object, input string) bool {
	parsed, err := document.Decode([]byte(input))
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

func (c Calls) add(body wire.ComputerAuthorityAdd, out *asked) func(context.Context) (capability.Recorded, error) {
	command := folder.AddCommand{SelectionID: value(body.SelectionId), Access: authority.Access(value(body.Access))}
	if picked := body.Picked; picked != nil {
		command.Picked = &folder.Picked{Answer: folder.PickAnswer(picked.Answer), Root: value(picked.Root), Label: value(picked.Label)}
		if picked.Identity != nil {
			command.Picked.Identity = authority.RootIdentity{Device: picked.Identity.Device, Inode: picked.Identity.Inode}
		}
	}
	return func(ctx context.Context) (capability.Recorded, error) {
		command.Facts = c.facts(false)
		result, err := c.Folders.Add(ctx, command)
		if err != nil {
			return capability.Recorded{}, err
		}
		out.answer.WorkspaceId = optional(result.WorkspaceID)
		return capability.Recorded{Status: result.Status, Code: result.Code}, nil
	}
}

func (c Calls) verify(body wire.ComputerAuthorityVerify, out *asked) (func(context.Context) (capability.Recorded, error), bool) {
	command := folder.VerifyCommand{WorkspaceID: body.WorkspaceId, CheckID: value(body.CheckId), Runtime: value(body.Runtime)}
	if body.ExpectedRevision != nil {
		revision, err := strconv.ParseUint(*body.ExpectedRevision, 10, 64)
		if err != nil {
			return nil, false
		}
		command.ExpectedRevision = &revision
	}
	return func(ctx context.Context) (capability.Recorded, error) {
		// This change has no slot of its own: whoever holds it works beside it.
		command.Facts = c.facts(c.Slot.Busy())
		result, err := c.Folders.Verify(ctx, command)
		if err != nil {
			return capability.Recorded{}, err
		}
		out.answer.WritableByOthers, out.answer.Drift = &result.WritableByOthers, optional(string(result.Drift))
		return capability.Recorded{Status: result.Status, Code: result.Code}, nil
	}, true
}

// facts is the desktop's admissions as the folders' owner asks them.
func (c Calls) facts(connecting bool) folder.Facts {
	held := c.Desktop.Facts()
	return folder.Facts{Agent: held.Agent, Connecting: connecting, Closed: held.Closed, Editing: held.Editing}
}

// shown is the document an answer carries. The command is over, so a request that
// ended meanwhile does not take its answer away.
func (c Calls) shown(ctx context.Context) (wire.SettingsDocumentState, error) {
	return c.State(context.WithoutCancel(ctx))
}

func (c Calls) changed(ctx context.Context, answer wire.ComputerAuthorityChanged) (*envelope.Outcome, error) {
	var err error
	answer.State, err = c.shown(ctx)
	return envelope.ShapedResult("ComputerAuthorityChanged", answer, err)
}

func (c Calls) change(ctx context.Context, body wire.ComputerAuthorityChange) (*envelope.Outcome, error) {
	read, ok := c.read(body)
	if !ok {
		return c.changed(ctx, wire.ComputerAuthorityChanged{Status: "refused", Code: optional(codeInput)})
	}
	// A failed check of a Codex that is not the saved one says nothing about it. It
	// is no change to admit or to stop anything for, and the desktop shows why the
	// check failed.
	if body.Change != nil && body.Change.Kind == "codexHostFailure" && c.Unchanged(ctx, *body.Change) {
		return c.changed(ctx, wire.ComputerAuthorityChanged{Status: "done"})
	}
	// A desktop that quits, or has not said what it knows, admits no command.
	if c.Desktop.Facts().Closed {
		return c.changed(ctx, wire.ComputerAuthorityChanged{Status: "refused", Code: optional(codeTransition)})
	}
	c.Commanded(ctx, false)
	defer c.Commanded(ctx, true)
	// The change itself is the owner's write: what such a write takes away is
	// marked until it is saved, and only such a write ends what is marked. A check
	// of a folder also writes when it fails and before it has succeeded, and the
	// record of a failed Codex check is a failure too, so neither is such a write.
	if body.Verify == nil && (body.Change == nil || body.Change.Kind != "codexHostFailure") {
		apply := read.command.Apply
		read.command.Apply = func(ctx context.Context) (capability.Recorded, error) { return apply(settingssvc.ByOwner(ctx)) }
		if announce := read.command.Announce; announce != nil {
			read.command.Announce = func(ctx context.Context) func(bool) string { return announce(settingssvc.ByOwner(ctx)) }
		}
	}
	result, err := c.Authority.Change(ctx, read.command)
	if err != nil {
		return nil, err
	}
	answer := read.answer
	answer.Status, answer.Code = names[result.Status], optional(result.Code)
	answer.Stopped, answer.Recorded = result.ConnectorStopped, result.SettingsStopped
	answer.HeldBy, answer.Running = optional(string(result.HeldBy)), optional(string(result.Running))
	return c.changed(ctx, answer)
}

// holders are the reservations of the authority by the desktop's kinds. A check
// takes the connector's slot instead: it changes nothing and excludes starts.
var holders = map[string]service.Holder{
	"agent": service.AgentAdmission, "update": service.AuthorityChange,
}

func (c Calls) hold(ctx context.Context, body wire.ComputerAuthorityHold) (*envelope.Outcome, error) {
	answer := wire.ComputerAuthorityHeld{Status: "refused", Code: optional(codeTransition)}
	var release func(service.Released)
	quiet, admitted := func() {}, false
	if body.Kind != "update" {
		admitted = !c.Desktop.Facts().Closed
	} else if still, ok := c.Desktop.QuietForUpdate(); !ok {
		answer.Code = optional(codeWork)
	} else if !c.Desktop.Facts().Closed && c.Running() {
		// Asked once no command can begin any more. A desktop that closed before
		// it asked, at Quit or to restore the earlier version, ends its commands
		// with its stop.
		still()
		answer.Code = optional(codeWork)
	} else {
		// Nothing begins until the update gives its hold back.
		quiet, admitted = still, true
	}
	if admitted {
		if holder, reserves := holders[body.Kind]; reserves {
			result, err := c.Authority.Hold(ctx, service.HoldCommand{Holder: holder})
			if err != nil {
				quiet()
				return nil, err
			}
			if result.Release == nil {
				quiet()
			} else {
				release = func(done service.Released) { result.Release(done); quiet() }
			}
			answer.HeldBy, answer.Running = optional(string(result.HeldBy)), optional(string(result.Running))
		} else if free, claimed := c.Slot.Hold(func() {}); claimed {
			// Beside the checks that run under it. The owner's Stop or removal
			// ends it, and then its release gives nothing back.
			release = func(service.Released) { free() }
		} else {
			answer.Code = optional(string(connector.RefusedRunning))
		}
	}
	if release != nil {
		id := c.NewID()
		c.Holds.Keep(ctx, id, release)
		answer.Status, answer.Code, answer.Id = "done", nil, &id
		if body.Kind == "update" && c.HandedOff != nil {
			answer.HandedOff = optional(c.HandedOff())
		}
	}
	var err error
	answer.State, err = c.shown(ctx)
	return envelope.ShapedResult("ComputerAuthorityHeld", answer, err)
}

func (c Calls) release(ctx context.Context, body wire.ComputerAuthorityRelease) (*envelope.Outcome, error) {
	c.Holds.Release(ctx, body.Id, body.AgentRunning == nil || *body.AgentRunning)
	return envelope.ShapedResult("ComputerAuthorityReleased", wire.ComputerAuthorityReleased{Status: "done"}, nil)
}

// effect is the method of one command. Its operation ID is consumed before the
// command runs, and a repeated one runs nothing.
func effect[In any](claim func(string) error, shape string, run func(context.Context, In) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var body In
		if request.OperationID == "" || envelope.DecodeBody(request, shape, &body) != nil {
			return envelope.InvalidRequest()
		}
		switch err := claim(request.OperationID); {
		case errors.Is(err, fence.ErrReused):
			return &envelope.Outcome{Status: "unknown", Code: codeRepeated}, nil
		case err != nil:
			return envelope.InvalidRequest()
		}
		return run(ctx, body)
	}}
}

// Methods are the three methods. A change lasts as long as a stop, and neither
// of the others may wait behind it, nor it hold a push of the facts back.
func (c Calls) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"computer.authority.change":  effect(c.Claim, "ComputerAuthorityChange", c.change),
		"computer.authority.hold":    effect(c.Claim, "ComputerAuthorityHold", c.hold),
		"computer.authority.release": effect(c.Claim, "ComputerAuthorityRelease", c.release),
	}
}
