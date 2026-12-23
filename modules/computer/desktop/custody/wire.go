package custody

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/computer/app/services/custody"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Calls is the desktop route of the connector key and the app verification: one
// method for each command of the key's owner. Every answer carries the settings
// as they then stand, and none carries the key or names its file.
//
// The key crosses the private pipe once, in the body of configure. It is held
// as a connector.Secret from here on, and no other place keeps the body.
type Calls struct {
	Custody *service.Service
	// State is the settings document as its owner now shows it.
	State func(context.Context) (wire.SettingsDocumentState, error)
	// Claim consumes an effect's operation ID before the effect.
	Claim func(string) error
}

// codeRepeated answers an operation ID already consumed. It is no answer about
// what that operation did: the desktop reads it as unknown.
const codeRepeated = "computer_custody_repeated"

var answered = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// answer is one outcome on the wire; fill adds what only this command answers.
func (c Calls) answer(ctx context.Context, outcome service.Outcome, fill func(*wire.ComputerCustodyAnswer)) (*desktop.Outcome, error) {
	state, err := c.State(ctx)
	if err != nil {
		return nil, err
	}
	body := wire.ComputerCustodyAnswer{Status: answered[outcome.Status], State: state}
	if outcome.Code != "" {
		body.Code = &outcome.Code
	}
	if fill != nil {
		fill(&body)
	}
	return desktop.ShapedResult("ComputerCustodyAnswer", body, nil)
}

// effected admits one effect's body under its operation identity.
func effected(request desktop.Request, shape string, into any) bool {
	return request.OperationID != "" && desktop.DecodeBody(request, shape, into) == nil
}

func recovery(held *service.Recovery) *wire.ComputerCustodyRecovery {
	if held == nil {
		return nil
	}
	return &wire.ComputerCustodyRecovery{Generation: desktop.Decimal(held.Generation), Revision: desktop.Decimal(held.Revision), TunnelId: held.TunnelID}
}

func value(optional *string) string {
	if optional == nil {
		return ""
	}
	return *optional
}

func scope(s wire.ComputerCustodyScope) connector.AppScope {
	return connector.AppScope{TunnelID: s.TunnelId, ConnectorGeneration: desktop.Uint(s.ConnectorGeneration),
		ComputerGeneration: desktop.Uint(s.ComputerGeneration), RuntimeGeneration: s.RuntimeGeneration,
		ChallengeSHA256: s.ChallengeSha256, BuildID: s.BuildId, WorkspaceID: s.WorkspaceId, AppName: value(s.AppName)}
}

func separate(asked wire.ComputerCustodySeparate) *service.Separate {
	s, b := asked.Expected, asked.Binding
	return &service.Separate{
		Scope: connector.SeparateScope{TunnelID: s.TunnelId, AppName: s.AppName, ConnectorGeneration: desktop.Uint(s.ConnectorGeneration),
			ComputerGeneration: desktop.Uint(s.ComputerGeneration), RuntimeGeneration: s.RuntimeGeneration,
			ChallengeSHA256: s.ChallengeSha256, BuildID: s.BuildId, WorkspaceID: s.WorkspaceId},
		Binding: connector.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration,
			RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration},
	}
}

func (c Calls) configure(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.ComputerCustodyConfigure
	if !effected(request, "ComputerCustodyConfigure", &body) {
		return desktop.InvalidRequest()
	}
	command := service.ConfigureCommand{TunnelID: body.TunnelId}
	if body.Key != nil {
		key := connector.NewSecret(*body.Key)
		command.Key = &key
	}
	if setup := body.Setup; setup != nil {
		command.Setup = &service.Setup{}
		if named := setup.Recovery; named != nil {
			command.Setup.Recovery = &service.Recovery{Generation: desktop.Uint(named.Generation), Revision: desktop.Uint(named.Revision), TunnelID: named.TunnelId}
		}
	}
	// What the request says of the reservation and the process is not read: the
	// owners in this process say it. Its members go once no desktop sends them.
	result, err := c.Custody.Configure(ctx, command)
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, func(a *wire.ComputerCustodyAnswer) { a.Recovery = recovery(result.Recovery) })
}

func (c Calls) attempted(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.ComputerCustodyAttempted
	if !desktop.DecodeRead(request, "ComputerCustodyAttempted", &body) {
		return desktop.InvalidRequest()
	}
	result, err := c.Custody.Attempted(ctx, service.AttemptedQuery{ChallengeSHA256: body.ChallengeSha256})
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, func(a *wire.ComputerCustodyAnswer) { a.Attempted = &result.Attempted })
}

func (c Calls) claim(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.ComputerCustodyClaim
	if !effected(request, "ComputerCustodyClaim", &body) {
		return desktop.InvalidRequest()
	}
	command := service.ClaimCommand{Scope: scope(body.Scope)}
	if body.Separate != nil {
		command.Separate = separate(*body.Separate)
	}
	result, err := c.Custody.Claim(ctx, command)
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, nil)
}

func (c Calls) clear(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.ComputerCustodyClear
	if !effected(request, "ComputerCustodyClear", &body) {
		return desktop.InvalidRequest()
	}
	result, err := c.Custody.Clear(ctx, service.ClearCommand{Scope: scope(body.Scope), Separate: body.Separate})
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, nil)
}

func (c Calls) attach(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.ComputerCustodyAttach
	if !effected(request, "ComputerCustodyAttach", &body) {
		return desktop.InvalidRequest()
	}
	var command service.AttachCommand
	if body.Wanted != nil {
		command.Wanted = &connector.Wanted{WorkspaceID: body.Wanted.WorkspaceId}
	}
	if body.Scope != nil {
		asked := scope(*body.Scope)
		command.Scope = &asked
	}
	result, err := c.Custody.Attach(ctx, command)
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, func(a *wire.ComputerCustodyAnswer) {
		if held := result.Evidence; held != nil {
			a.Evidence = &wire.ComputerCustodyEvidence{RuntimeGeneration: held.RuntimeGeneration,
				ComputerGeneration: desktop.Decimal(held.ComputerGeneration), WorkspaceId: held.WorkspaceID,
				ChallengeSha256: held.ChallengeSHA256, ReceiptSha256: held.ReceiptSHA256}
		}
	})
}

func (c Calls) settle(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.Empty
	if !effected(request, "Empty", &body) {
		return desktop.InvalidRequest()
	}
	result, err := c.Custody.Settle(ctx, service.SettleCommand{})
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, func(a *wire.ComputerCustodyAnswer) { a.Stored = result.Stored })
}

// Methods are the key's methods. Each may wait for the key owner's turn or the
// settings writer's, so none holds the ordinary lane.
func (c Calls) Methods() map[string]desktop.Method {
	method := func(handle func(context.Context, desktop.Request) (*desktop.Outcome, error)) desktop.Method {
		return desktop.Method{Concurrent: true, Handle: handle}
	}
	// An effect without an operation ID is refused by its handler.
	effect := func(handle func(context.Context, desktop.Request) (*desktop.Outcome, error)) desktop.Method {
		return method(func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
			if request.OperationID != "" {
				switch err := c.Claim(request.OperationID); {
				case errors.Is(err, fence.ErrReused):
					return &desktop.Outcome{Status: "refused", Code: codeRepeated}, nil
				case err != nil:
					return desktop.InvalidRequest()
				}
			}
			return handle(ctx, request)
		})
	}
	return map[string]desktop.Method{
		"computer.custody.configure": effect(c.configure),
		"computer.custody.attempted": method(c.attempted),
		"computer.custody.claim":     effect(c.claim),
		"computer.custody.clear":     effect(c.clear),
		"computer.custody.attach":    effect(c.attach),
		"computer.custody.settle":    effect(c.settle),
	}
}
