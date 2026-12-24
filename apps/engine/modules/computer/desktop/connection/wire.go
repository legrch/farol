package connection

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/transport/desktop"
)

// Calls is the desktop route of the connector's life. Every answer of a command
// carries the settings as they then stand.
//
// The key crosses the private pipe once, in the body of connect. It is held as a
// connector.Secret from here on, and no other place keeps the body.
type Calls struct {
	Connection *app.Service
	// State is the settings document as its owner now shows it.
	State func(context.Context) (wire.SettingsDocumentState, error)
	// Claim consumes an effect's operation ID before the effect.
	Claim func(string) error
}

// codeRepeated answers an operation ID already consumed: what that operation did
// is not known here.
const codeRepeated = "computer_connection_repeated"

// codeInput answers a kind without the members it needs.
const codeInput = "SETTINGS_INPUT_INVALID"

var statuses = map[app.Status]string{app.Done: "done", app.Refused: "refused", app.Unknown: "unknown"}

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

// millis is a time as the wire spells it, absent where there is none.
func millis(at time.Time) *string {
	if at.IsZero() {
		return nil
	}
	text := desktop.Decimal(uint64(at.UnixMilli()))
	return &text
}

// proven is a flag the wire carries only where it holds.
func proven(holds bool) *bool {
	if !holds {
		return nil
	}
	return &holds
}

func attempt(held *capability.ConnectionAttempt) *wire.ComputerConnectorAttempt {
	if held == nil {
		return nil
	}
	return &wire.ComputerConnectorAttempt{RequestId: held.RequestID, OperationId: held.OperationID, Unknown: held.Unknown}
}

func evidence(held *capability.ConnectionEvidence) *wire.ComputerConnectorEvidence {
	if held == nil {
		return nil
	}
	return &wire.ComputerConnectorEvidence{RuntimeGeneration: held.RuntimeGeneration,
		ComputerGeneration: desktop.Decimal(held.ComputerGeneration), BuildId: held.BuildID}
}

func binding(held connector.Binding) wire.ComputerConnectorBinding {
	return wire.ComputerConnectorBinding{BuildId: held.BuildID, ProfileId: held.ProfileID, BackendGeneration: held.BackendGeneration,
		RuntimeId: held.RuntimeID, ConnectorGeneration: held.ConnectorGeneration}
}

// session is nil where none was opened in this run.
func session(held connector.Session) *wire.ComputerConnectorSession {
	if held == (connector.Session{}) {
		return nil
	}
	return &wire.ComputerConnectorSession{Binding: binding(held.Binding), Open: held.Open, Ended: optional(string(held.Ended))}
}

func restarts(taken connector.Restarts) []wire.ComputerConnectorRestart {
	told := make([]wire.ComputerConnectorRestart, 0, len(taken))
	for _, at := range taken {
		if at > 0 {
			told = append(told, wire.ComputerConnectorRestart{AtMillis: desktop.Decimal(uint64(at))})
		}
	}
	return told
}

// restarted reads them back. The shape bounds their number.
func restarted(told *[]wire.ComputerConnectorRestart) (taken connector.Restarts) {
	if told == nil {
		return taken
	}
	for number, one := range (*told)[:min(len(*told), len(taken))] {
		taken[number] = int64(min(desktop.Uint(one.AtMillis), math.MaxInt64))
	}
	return taken
}

// shown is the document an answer carries. The command is over, so a request that
// ended meanwhile does not take its answer away.
func (c Calls) shown(ctx context.Context) (wire.SettingsDocumentState, error) {
	return c.State(context.WithoutCancel(ctx))
}

func (c Calls) start(ctx context.Context, body wire.ComputerConnectorStart) (*desktop.Outcome, error) {
	result, err := c.Connection.Start(ctx, app.StartCommand{Repair: body.Kind == "repair"})
	if err != nil {
		return nil, err
	}
	state, err := c.shown(ctx)
	return desktop.ShapedResult("ComputerConnectorStarted", wire.ComputerConnectorStarted{Status: statuses[result.Status],
		Code: optional(result.Code), RetryAtMillis: millis(result.RetryAt), State: state, Attempt: attempt(result.Attempt), Evidence: evidence(result.Evidence),
		ClientGone: proven(result.Gone)}, err)
}

func (c Calls) stop(ctx context.Context, body wire.ComputerConnectorStop) (*desktop.Outcome, error) {
	bounded := ctx
	if body.DeadlineMillis != nil {
		// A deadline that is over bounds the waiting to nothing; the halt runs all
		// the same.
		until := time.UnixMilli(int64(min(desktop.Uint(*body.DeadlineMillis), math.MaxInt64)))
		own, done := context.WithDeadline(ctx, until)
		defer done()
		bounded = own
	}
	result, err := c.Connection.Stop(bounded, app.StopCommand{By: app.Stopper(body.Kind)})
	if err != nil {
		return nil, err
	}
	state, err := c.shown(ctx)
	return desktop.ShapedResult("ComputerConnectorStopped", wire.ComputerConnectorStopped{Status: statuses[result.Status],
		Code: optional(result.Code), State: state, Drain: optional(result.Drain)}, err)
}

func (c Calls) connect(ctx context.Context, body wire.ComputerConnectorConnect) (*desktop.Outcome, error) {
	command := app.ConnectCommand{TunnelID: body.TunnelId}
	if body.Key != nil {
		key := connector.NewSecret(*body.Key)
		command.Key = &key
	}
	if named := body.Recovery; named != nil {
		command.Recovery = &capability.KeyRecovery{Generation: desktop.Uint(named.Generation), Revision: desktop.Uint(named.Revision), TunnelID: named.TunnelId}
	}
	result, err := c.Connection.Connect(ctx, command)
	if err != nil {
		return nil, err
	}
	state, err := c.shown(ctx)
	answer := wire.ComputerConnectorConnected{Status: statuses[result.Status], Code: optional(result.Code), Step: string(result.Step),
		RetryAtMillis: millis(result.RetryAt), State: state, Attempt: attempt(result.Attempt), Evidence: evidence(result.Evidence), ClientGone: proven(result.Gone)}
	if held := result.Recovery; held != nil {
		answer.Recovery = &wire.ComputerCustodyRecovery{Generation: desktop.Decimal(held.Generation), Revision: desktop.Decimal(held.Revision), TunnelId: held.TunnelID}
	}
	return desktop.ShapedResult("ComputerConnectorConnected", answer, err)
}

func (c Calls) observe(ctx context.Context, body wire.ComputerConnectorObserve) (*desktop.Outcome, error) {
	until, err := exchange.Deadline(desktop.Uint(body.DeadlineMillis))
	if err != nil {
		return desktop.InvalidRequest()
	}
	waiting, done := context.WithDeadline(ctx, until)
	defer done()
	seen, err := c.Connection.Watch(waiting, app.WatchQuery{After: desktop.Uint(body.After)})
	if err != nil {
		return nil, err
	}
	reports := make([]wire.ComputerConnectorReport, 0, len(seen.Reports))
	for _, report := range seen.Reports {
		reports = append(reports, wire.ComputerConnectorReport{Sequence: desktop.Decimal(report.Sequence),
			Binding:            binding(report.Binding),
			ComputerGeneration: desktop.Decimal(report.ComputerGeneration), ConnectorGeneration: strconv.FormatUint(report.ConnectorGeneration, 10),
			Code: report.Code, Disposition: optional(report.Disposition)})
	}
	return desktop.ShapedResult("ComputerConnectorObserved", wire.ComputerConnectorObserved{Sequence: desktop.Decimal(seen.Sequence),
		Running: seen.Running, Unresolved: seen.Unresolved, Starting: seen.Starting, Busy: seen.Busy, Reserved: seen.Reserved,
		RuntimeGeneration: optional(seen.Runtime), Session: session(seen.Session), Folder: optional(string(seen.Folder)),
		Restoring: seen.Restoring, EarlierClient: optional(string(seen.Earlier)), KeepsStopping: seen.KeepsStopping,
		Restarts: restarts(seen.Restarts), Reports: reports}, nil)
}

func (c Calls) signal(ctx context.Context, body wire.ComputerConnectorSignal) (*desktop.Outcome, error) {
	if _, err := c.Connection.Signal(ctx, app.SignalCommand{Event: app.Event(body.Kind)}); err != nil {
		return nil, err
	}
	return desktop.ShapedResult("ComputerConnectorSignalled", wire.ComputerConnectorSignalled{Status: "done"}, nil)
}

func signalled(outcome app.Outcome, run string, err error) (*desktop.Outcome, error) {
	return desktop.ShapedResult("ComputerResumeSignalled", wire.ComputerResumeSignalled{Status: statuses[outcome.Status],
		Code: optional(outcome.Code), Outcome: optional(run)}, err)
}

func (c Calls) resume(ctx context.Context, body wire.ComputerResumeSignal) (*desktop.Outcome, error) {
	// Each kind carries its own members and no other's.
	if (body.Kind == "launch") != (body.Launch != nil) || (body.Kind == "calledoff") != (body.Drain != nil) {
		return signalled(app.Outcome{Status: app.Refused, Code: codeInput}, "", nil)
	}
	done := app.Outcome{Status: app.Done}
	switch body.Kind {
	case "launch":
		result, err := c.Connection.Launch(ctx, app.LaunchCommand{Restarts: restarted(body.Launch.Restarts), ConnectionLaunch: capability.ConnectionLaunch{
			Environment: body.Launch.Environment, BuildEnvironment: body.Launch.BuildEnvironment,
			PreviousRunClean: body.Launch.PreviousRunClean, Settled: body.Launch.Settled,
			Successor: body.Launch.Successor != nil && *body.Launch.Successor}})
		if err != nil {
			return nil, err
		}
		return signalled(result.Outcome, result.Run, nil)
	case "calledoff":
		result, err := c.Connection.CalledOff(ctx, app.CalledOffCommand{Drain: value(body.Drain)})
		if err != nil {
			return nil, err
		}
		return signalled(result.Outcome, result.Run, nil)
	case "supersede":
		_, err := c.Connection.Supersede(ctx, app.SupersedeCommand{})
		return signalled(done, "", err)
	case "close":
		_, err := c.Connection.Close(ctx, app.CloseCommand{})
		return signalled(done, "", err)
	}
	_, err := c.Connection.Commanded(ctx, app.CommandedCommand{Answered: true})
	return signalled(done, "", err)
}

// effect is the method of one command. Its operation ID is consumed before the
// command runs, and a repeated one runs nothing.
func effect[In any](claim func(string) error, shape string, run func(context.Context, In) (*desktop.Outcome, error)) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var body In
		if request.OperationID == "" || desktop.DecodeBody(request, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		switch err := claim(request.OperationID); {
		case errors.Is(err, fence.ErrReused):
			return &desktop.Outcome{Status: "unknown", Code: codeRepeated}, nil
		case err != nil:
			return desktop.InvalidRequest()
		}
		return run(ctx, body)
	}}
}

// Methods are the connector's methods. A start and a Stop last as long as what
// they wait for, and an observation waits for news, so none holds the ordinary
// lane: whoever needs an order between two of them waits for the first answer.
func (c Calls) Methods() map[string]desktop.Method {
	start := effect(c.Claim, "ComputerConnectorStart", c.start)
	// One method carries it for every start of this process: a connect's and the
	// launch's own resume too.
	start.PeerGone = func() { _, _ = c.Connection.Abandon(context.Background(), app.AbandonCommand{}) }
	return map[string]desktop.Method{
		"computer.connector.start":   start,
		"computer.connector.stop":    effect(c.Claim, "ComputerConnectorStop", c.stop),
		"computer.connector.connect": effect(c.Claim, "ComputerConnectorConnect", c.connect),
		"computer.connector.signal":  effect(c.Claim, "ComputerConnectorSignal", c.signal),
		"computer.resume.signal":     effect(c.Claim, "ComputerResumeSignal", c.resume),
		"computer.connector.observe": {Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
			var body wire.ComputerConnectorObserve
			if !desktop.DecodeRead(request, "ComputerConnectorObserve", &body) {
				return desktop.InvalidRequest()
			}
			return c.observe(ctx, body)
		}},
	}
}
