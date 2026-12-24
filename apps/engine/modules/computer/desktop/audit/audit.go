// Package audit is the desktop backend's door to the operations log: the closed
// pipe methods a recording process calls, and the background work that reads how
// started processes ended.
package audit

import (
	"bytes"
	"context"
	"time"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Log serves one backend lifetime's operations log.
type Log struct {
	Service *service.Service
	// Runner is the background work, nil where none was started.
	Runner *Runner
	calls  *calls
}

// New serves log, with runner as its background work. No call waits for it
// longer than the pipes allow.
func New(log *service.Service, runner *Runner) Log {
	return Log{Service: log, Runner: runner, calls: &calls{bound: callBound}}
}

// method admits one strict request and lets calls run beside each other: the
// service orders them itself, and a log call never waits behind other work.
func method[T any](shape string, serve func(context.Context, envelope.Request, T) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var value T
		if !envelope.DecodeRead(request, shape, &value) {
			return envelope.InvalidRequest()
		}
		return serve(ctx, request, value)
	}}
}

// stopBound is how long a closing backend waits for the background turn.
const stopBound = 2 * time.Second

// closingBound is how long the closing flush waits for it: the writer's own
// wait for the answer is as short.
const closingBound = 500 * time.Millisecond

// Host is what the desktop's own pipe calls. Only its closing flush ends the
// background work.
func (l Log) Host() map[string]envelope.Method {
	methods := l.writers()
	methods["operation.log.snapshot"] = l.calls.reads(method("OperationLogSnapshotRequest", l.snapshot))
	methods["operation.log.interrupted"] = l.calls.writes(method("OperationLogInterruptedRequest", l.interrupted))
	methods["operation.log.flush"] = method("OperationLogFlushRequest", func(ctx context.Context, _ envelope.Request, value wire.OperationLogFlushRequest) (*envelope.Outcome, error) {
		// The work ends first, so that what it appends is on disk before the
		// answer.
		drained := value.Closing == nil || !*value.Closing || l.stop(ctx, closingBound)
		return l.calls.write(ctx, func(ctx context.Context) (*envelope.Outcome, error) {
			if value.Closing != nil && *value.Closing {
				// The core's stop begins here. A start that is not written is
				// already counted and never holds the flush back.
				_, _ = l.Service.Stop(ctx, service.StopCommand{})
			}
			return l.flush(ctx, value, drained)
		})
	})
	return methods
}

// Socket is what an attached MCP process calls. authorize is the current path
// authority of that attachment, under which a diagnostic lookup runs; without
// it nothing is found.
func (l Log) Socket(authorize envelope.Method) map[string]envelope.Method {
	methods := l.writers()
	// An attached process is told the names and never tells them.
	methods["operation.log.labels"] = l.calls.writes(method("OperationLogLabelsRequest", func(ctx context.Context, request envelope.Request, value wire.OperationLogLabelsRequest) (*envelope.Outcome, error) {
		if value.Workspaces != nil {
			return envelope.InvalidRequest()
		}
		return l.label(ctx, request, value)
	}))
	methods["operation.log.lookup"] = l.calls.reads(method("OperationLogLookupRequest", l.lookup(authorize)))
	methods["operation.log.flush"] = l.calls.writes(method("OperationLogFlushRequest", func(ctx context.Context, _ envelope.Request, value wire.OperationLogFlushRequest) (*envelope.Outcome, error) {
		return l.flush(ctx, value, true)
	}))
	return methods
}

// writers are the calls every recording process makes.
func (l Log) writers() map[string]envelope.Method {
	return map[string]envelope.Method{
		"operation.log.append": l.calls.writes(method("OperationLogAppendRequest", l.append)),
		"operation.log.labels": l.calls.writes(method("OperationLogLabelsRequest", l.label)),
	}
}

// stoppedBound is how long a closing backend waits to record the end of its own
// stop. The desktop ends a core one second after closing its pipe.
const stoppedBound = 300 * time.Millisecond

// Stopped records the end of the stop the closing flush began, after the other
// owners closed; confirmed is that all of them did. A log that is stalled keeps
// only the start.
func (l Log) Stopped(confirmed bool) {
	ctx, cancel := context.WithTimeout(context.Background(), stoppedBound)
	defer cancel()
	_, _ = l.calls.begin(ctx, context.WithoutCancel(ctx), true, func(ctx context.Context) (*envelope.Outcome, error) {
		_, err := l.Service.Stopped(ctx, service.StoppedCommand{Confirmed: confirmed})
		return nil, err
	})
}

// joinBound is how long a closing backend waits for the calls' work before the
// owners it uses are released. The desktop ends a core one second after closing
// its pipe.
const joinBound = 500 * time.Millisecond

// Close ends the background work of a closing backend and joins the calls'.
func (l Log) Close() {
	l.stop(context.Background(), stopBound)
	ctx, cancel := context.WithTimeout(context.Background(), joinBound)
	defer cancel()
	l.calls.join(ctx)
}

// stop ends the background work, reporting whether it ended within bound.
func (l Log) stop(ctx context.Context, bound time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	return l.Runner.Stop(ctx)
}

func (l Log) append(ctx context.Context, _ envelope.Request, value wire.OperationLogAppendRequest) (*envelope.Outcome, error) {
	command := service.AppendCommand{Writer: value.Writer, Counters: value.Diagnostics, GivenUp: givenUp(ctx),
		Items: make([]service.Item, len(value.Entries))}
	for n, item := range value.Entries {
		command.Items[n] = service.Item{Event: item.Event, Workspace: item.WorkspaceId}
	}
	result, err := l.Service.Append(ctx, command)
	if err != nil {
		return envelope.Result(nil, err)
	}
	return envelope.Result(wire.OperationLogAppendResponse{Entries: result.Entries, Saved: result.Saved}, nil)
}

func (l Log) label(ctx context.Context, _ envelope.Request, value wire.OperationLogLabelsRequest) (*envelope.Outcome, error) {
	command := service.LabelCommand{Set: value.Workspaces != nil}
	if value.Workspaces != nil {
		for _, each := range *value.Workspaces {
			command.Workspaces = append(command.Workspaces, service.Workspace{ID: each.Id, Label: each.Label})
		}
	}
	result, err := l.Service.Label(ctx, command)
	if err != nil {
		return envelope.Result(nil, err)
	}
	response := wire.OperationLogLabelsResponse{Saved: result.Saved, Workspaces: []wire.OperationLogWorkspace{}}
	for _, each := range result.Workspaces {
		response.Workspaces = append(response.Workspaces, wire.OperationLogWorkspace{Id: each.ID, Label: each.Label})
	}
	return envelope.Result(response, nil)
}

func (l Log) snapshot(ctx context.Context, _ envelope.Request, value wire.OperationLogSnapshotRequest) (*envelope.Outcome, error) {
	query := service.SnapshotQuery{Writer: value.Writer}
	if value.Known != nil {
		query.Known = *value.Known
	}
	if value.Cursor != nil {
		query.Cursor = *value.Cursor
	}
	result, err := l.Service.Snapshot(ctx, query)
	if err != nil {
		return envelope.Result(nil, err)
	}
	response := wire.OperationLogSnapshotResponse{Revision: result.Revision, Names: result.Names, Unchanged: result.Unchanged, Diagnostics: result.Counters,
		CorruptLines: uint32(result.Corrupt), ReadIncomplete: result.Incomplete,
		Entries: append(append([]byte{'['}, bytes.Join(result.Entries, []byte{','})...), ']')}
	if result.Next != "" {
		response.Next = &result.Next
	}
	if result.Since != "" {
		response.Since = &result.Since
	}
	return envelope.Result(response, nil)
}

func (l Log) interrupted(ctx context.Context, _ envelope.Request, _ wire.OperationLogInterruptedRequest) (*envelope.Outcome, error) {
	result, err := l.Service.Notice(ctx, service.NoticeCommand{})
	if err != nil {
		return envelope.Result(nil, err)
	}
	return envelope.Result(wire.OperationLogInterruptedResponse{Recorded: result.Recorded}, nil)
}

func (l Log) flush(ctx context.Context, value wire.OperationLogFlushRequest, drained bool) (*envelope.Outcome, error) {
	result, err := l.Service.Flush(ctx, service.FlushCommand{Writer: value.Writer, Counters: value.Diagnostics})
	if err != nil {
		return envelope.Result(nil, err)
	}
	return envelope.Result(wire.OperationLogFlushResponse{Saved: result.Saved, Drained: drained}, nil)
}
