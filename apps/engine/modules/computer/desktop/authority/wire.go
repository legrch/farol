package authority

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Owner is the owner of the authority as the desktop reaches it.
type Owner interface {
	Apply(context.Context, service.ApplyCommand) (*service.ApplyResult, error)
	Acquire(context.Context, service.AcquireCommand) (*service.AcquireResult, error)
	Release(context.Context, service.ReleaseCommand) (*service.ReleaseResult, error)
}

// Calls is the desktop route of a change of the Computer's authority: the change
// itself, and the hold and the release of the work that excludes one. A change
// and a hold carry the settings as they then stand.
type Calls struct {
	Authority Owner
	// State is the settings document as its owner now shows it.
	State func(context.Context) (wire.SettingsDocumentState, error)
	// Claim consumes an effect's operation ID before the effect.
	Claim func(string) error
}

// codeRepeated answers an operation ID already consumed: what that operation did is
// not known here.
const codeRepeated = "computer_authority_repeated"

var names = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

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

// revision is a decimal, which the wire has checked.
func revision(text *string) (*uint64, error) {
	if text == nil {
		return nil, nil
	}
	number, err := strconv.ParseUint(*text, 10, 64)
	return &number, err
}

// shown is the document an answer carries. The command is over, so a request that
// ended meanwhile does not take its answer away.
func (c Calls) shown(ctx context.Context) (wire.SettingsDocumentState, error) {
	return c.State(context.WithoutCancel(ctx))
}

func asked(body wire.ComputerAuthorityChange) (service.ApplyCommand, error) {
	command := service.ApplyCommand{Command: body.Command}
	if change := body.Change; change != nil {
		over, err := revision(change.Revision)
		if err != nil {
			return command, err
		}
		command.Change = &capability.AuthorityChange{Kind: change.Kind, Now: change.Now, Revision: over, Input: []byte(change.Input)}
	}
	if add := body.Add; add != nil {
		command.Add = &capability.AuthorityAddition{SelectionID: value(add.SelectionId), Access: authority.Access(value(add.Access))}
		if picked := add.Picked; picked != nil {
			command.Add.Picked = &capability.AuthorityPicked{Answer: picked.Answer, Root: value(picked.Root), Label: value(picked.Label)}
			if picked.Identity != nil {
				command.Add.Picked.Identity = authority.RootIdentity{Device: picked.Identity.Device, Inode: picked.Identity.Inode}
			}
		}
	}
	if verify := body.Verify; verify != nil {
		over, err := revision(verify.ExpectedRevision)
		if err != nil {
			return command, err
		}
		command.Verify = &capability.AuthorityVerification{WorkspaceID: verify.WorkspaceId, CheckID: value(verify.CheckId),
			Runtime: value(verify.Runtime), Revision: over}
	}
	return command, nil
}

func (c Calls) change(ctx context.Context, body wire.ComputerAuthorityChange) (*envelope.Outcome, error) {
	command, err := asked(body)
	if err != nil {
		return envelope.InvalidRequest()
	}
	result, err := c.Authority.Apply(ctx, command)
	if err != nil {
		return nil, err
	}
	answer := wire.ComputerAuthorityChanged{Status: names[result.Status], Code: optional(result.Code),
		Stopped: result.ConnectorStopped, Recorded: result.SettingsStopped,
		HeldBy: optional(string(result.HeldBy)), Running: optional(string(result.Running)), WorkspaceId: optional(result.WorkspaceID)}
	if verified := result.Verified; verified != nil {
		answer.WritableByOthers, answer.Drift = &verified.WritableByOthers, optional(string(verified.Drift))
	}
	answer.State, err = c.shown(ctx)
	return envelope.ShapedResult("ComputerAuthorityChanged", answer, err)
}

func (c Calls) hold(ctx context.Context, body wire.ComputerAuthorityHold) (*envelope.Outcome, error) {
	result, err := c.Authority.Acquire(ctx, service.AcquireCommand{Update: body.Kind == "update", Connection: ctx})
	if err != nil {
		return nil, err
	}
	answer := wire.ComputerAuthorityHeld{Status: names[result.Status], Code: optional(result.Code), Id: optional(result.ID),
		HeldBy: optional(string(result.HeldBy)), Running: optional(string(result.Running)), HandedOff: optional(result.HandedOff)}
	answer.State, err = c.shown(ctx)
	return envelope.ShapedResult("ComputerAuthorityHeld", answer, err)
}

func (c Calls) release(ctx context.Context, body wire.ComputerAuthorityRelease) (*envelope.Outcome, error) {
	_, err := c.Authority.Release(ctx, service.ReleaseCommand{ID: body.Id, Connection: ctx})
	return envelope.ShapedResult("ComputerAuthorityReleased", wire.ComputerAuthorityReleased{Status: "done"}, err)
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
