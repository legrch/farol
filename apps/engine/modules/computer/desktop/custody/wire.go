package custody

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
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
func (c Calls) answer(ctx context.Context, outcome service.Outcome, fill func(*wire.ComputerCustodyAnswer)) (*envelope.Outcome, error) {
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
	return envelope.ShapedResult("ComputerCustodyAnswer", body, nil)
}

// effected admits one effect's body under its operation identity.
func effected(request envelope.Request, shape string, into any) bool {
	return request.OperationID != "" && envelope.DecodeBody(request, shape, into) == nil
}

func recovery(held *service.Recovery) *wire.ComputerCustodyRecovery {
	if held == nil {
		return nil
	}
	return &wire.ComputerCustodyRecovery{Generation: envelope.Decimal(held.Generation), Revision: envelope.Decimal(held.Revision), TunnelId: held.TunnelID}
}

func value(optional *string) string {
	if optional == nil {
		return ""
	}
	return *optional
}

func scope(s wire.ComputerCustodyScope) connector.AppScope {
	return connector.AppScope{TunnelID: s.TunnelId, ConnectorGeneration: envelope.Uint(s.ConnectorGeneration),
		ComputerGeneration: envelope.Uint(s.ComputerGeneration), RuntimeGeneration: s.RuntimeGeneration,
		ChallengeSHA256: s.ChallengeSha256, BuildID: s.BuildId, WorkspaceID: s.WorkspaceId, AppName: value(s.AppName)}
}

func scopeAnswer(s connector.AppScope) wire.ComputerCustodyScope {
	return wire.ComputerCustodyScope{TunnelId: s.TunnelID, ConnectorGeneration: envelope.Decimal(s.ConnectorGeneration),
		ComputerGeneration: envelope.Decimal(s.ComputerGeneration), RuntimeGeneration: s.RuntimeGeneration,
		ChallengeSha256: s.ChallengeSHA256, BuildId: s.BuildID, WorkspaceId: s.WorkspaceID, AppName: &s.AppName}
}

func separateScope(s wire.ComputerCustodySeparateScope) connector.SeparateScope {
	return connector.SeparateScope{TunnelID: s.TunnelId, AppName: s.AppName, ConnectorGeneration: envelope.Uint(s.ConnectorGeneration),
		ComputerGeneration: envelope.Uint(s.ComputerGeneration), RuntimeGeneration: s.RuntimeGeneration,
		ChallengeSHA256: s.ChallengeSha256, BuildID: s.BuildId, WorkspaceID: s.WorkspaceId}
}

func separate(asked wire.ComputerCustodySeparate) *service.Separate {
	b := asked.Binding
	return &service.Separate{
		Scope: separateScope(asked.Expected),
		Binding: connector.Binding{BuildID: b.BuildId, ProfileID: b.ProfileId, BackendGeneration: b.BackendGeneration,
			RuntimeID: b.RuntimeId, ConnectorGeneration: b.ConnectorGeneration},
	}
}

func (c Calls) configure(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerCustodyConfigure
	if !effected(request, "ComputerCustodyConfigure", &body) {
		return envelope.InvalidRequest()
	}
	command := service.ConfigureCommand{TunnelID: body.TunnelId}
	if body.Key != nil {
		key := connector.NewSecret(*body.Key)
		command.Key = &key
	}
	if setup := body.Setup; setup != nil {
		command.Setup = &service.Setup{}
		if named := setup.Recovery; named != nil {
			command.Setup.Recovery = &service.Recovery{Generation: envelope.Uint(named.Generation), Revision: envelope.Uint(named.Revision), TunnelID: named.TunnelId}
		}
	}
	result, err := c.Custody.Configure(ctx, command)
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, func(a *wire.ComputerCustodyAnswer) { a.Recovery = recovery(result.Recovery) })
}

func (c Calls) begin(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerCustodyBegin
	if !envelope.DecodeRead(request, "ComputerCustodyBegin", &body) {
		return envelope.InvalidRequest()
	}
	var query service.BeginQuery
	if body.Scope != nil {
		asked := scope(*body.Scope)
		query.Scope = &asked
	}
	if body.Separate != nil {
		asked := separateScope(*body.Separate)
		query.Separate = &asked
	}
	result, err := c.Custody.Begin(ctx, query)
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, func(a *wire.ComputerCustodyAnswer) {
		if result.Status == service.Done {
			a.Begun = &wire.ComputerCustodyBegun{Scope: scopeAnswer(result.Scope), Prompt: result.Prompt}
		}
	})
}

func (c Calls) claim(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerCustodyClaim
	if !effected(request, "ComputerCustodyClaim", &body) {
		return envelope.InvalidRequest()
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

func (c Calls) clear(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerCustodyClear
	if !effected(request, "ComputerCustodyClear", &body) {
		return envelope.InvalidRequest()
	}
	result, err := c.Custody.Clear(ctx, service.ClearCommand{Scope: scope(body.Scope), Separate: body.Separate})
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, nil)
}

func (c Calls) attach(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerCustodyAttach
	if !effected(request, "ComputerCustodyAttach", &body) {
		return envelope.InvalidRequest()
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
				ComputerGeneration: envelope.Decimal(held.ComputerGeneration), WorkspaceId: held.WorkspaceID,
				ChallengeSha256: held.ChallengeSHA256, ReceiptSha256: held.ReceiptSHA256}
		}
	})
}

func (c Calls) settle(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.Empty
	if !effected(request, "Empty", &body) {
		return envelope.InvalidRequest()
	}
	result, err := c.Custody.Settle(ctx, service.SettleCommand{})
	if err != nil {
		return nil, err
	}
	return c.answer(ctx, result.Outcome, func(a *wire.ComputerCustodyAnswer) { a.Stored = result.Stored })
}

// Methods are the key's methods. Each may wait for the key owner's turn or the
// settings writer's, so none holds the ordinary lane.
func (c Calls) Methods() map[string]envelope.Method {
	method := func(handle func(context.Context, envelope.Request) (*envelope.Outcome, error)) envelope.Method {
		return envelope.Method{Concurrent: true, Handle: handle}
	}
	// An effect without an operation ID is refused by its handler.
	effect := func(handle func(context.Context, envelope.Request) (*envelope.Outcome, error)) envelope.Method {
		return method(func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			if request.OperationID != "" {
				switch err := c.Claim(request.OperationID); {
				case errors.Is(err, fence.ErrReused):
					return &envelope.Outcome{Status: "refused", Code: codeRepeated}, nil
				case err != nil:
					return envelope.InvalidRequest()
				}
			}
			return handle(ctx, request)
		})
	}
	return map[string]envelope.Method{
		"computer.custody.configure": effect(c.configure),
		"computer.custody.begin":     method(c.begin),
		"computer.custody.claim":     effect(c.claim),
		"computer.custody.clear":     effect(c.clear),
		"computer.custody.attach":    effect(c.attach),
		"computer.custody.settle":    effect(c.settle),
	}
}
