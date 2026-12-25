// Package host is the desktop route of the facts only the desktop knows: one
// method pushes them whole, two enter and leave a task or an edit.
//
// The three handlers never block and are never refused for backpressure, but
// each is served after every earlier request that is not Concurrent: a push that
// follows the answer of another command is taken after it, and a leave after its
// enter. So a long call must stay Concurrent, or a Quit's push waits behind it.
package host

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// codeRepeated answers an envelope operation ID already consumed.
const codeRepeated = "computer_desktop_repeated"

type adapter struct {
	owner *app.Service
	mu    sync.Mutex
	// claimed holds every envelope operation ID of this backend lifetime.
	claimed *fence.Fence
}

// Methods exposes the three methods over one owner of the facts.
func Methods(owner *app.Service) map[string]envelope.Method {
	a := &adapter{owner: owner, claimed: fence.New()}
	return map[string]envelope.Method{
		"computer.desktop.facts": a.method("ComputerDesktopFactsRequest", a.push),
		"computer.desktop.enter": a.method("ComputerDesktopEnterRequest", a.enter),
		"computer.desktop.leave": a.method("ComputerDesktopLeaveRequest", a.leave),
	}
}

// method checks the request and consumes its operation ID before serve has any
// effect.
func (a *adapter) method(shape string, serve func(context.Context, json.RawMessage) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
			return envelope.InvalidRequest()
		}
		a.mu.Lock()
		err := a.claimed.Claim(r.OperationID)
		a.mu.Unlock()
		if err != nil {
			return &envelope.Outcome{Status: "unknown", Code: codeRepeated}, nil
		}
		return serve(ctx, r.Body)
	}}
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func answered(body any) (*envelope.Outcome, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &envelope.Outcome{Status: "ok", Data: data}, nil
}

func (a *adapter) push(ctx context.Context, raw json.RawMessage) (*envelope.Outcome, error) {
	var request wire.ComputerDesktopFactsRequest
	if json.Unmarshal(raw, &request) != nil {
		return envelope.InvalidRequest()
	}
	counter, err := strconv.ParseUint(request.Counter, 10, 64)
	if err != nil {
		return envelope.InvalidRequest()
	}
	snapshot := app.Snapshot{Quit: request.Quit, Update: request.Update, Agent: request.Agent,
		Configuring: request.Configuring, Fresh: request.Fresh}
	if fenced := request.Fence; fenced != nil {
		recovery := &connector.FenceRecovery{Status: fenced.Status}
		if fenced.Code != nil {
			recovery.Code = *fenced.Code
		}
		if fenced.Held != nil {
			recovery.Held = *fenced.Held
		}
		snapshot.Fence = recovery
	}
	if told := request.Resources; told != nil {
		snapshot.Resources = &app.Resources{Executable: told.Executable, Directory: told.Directory, Pinned: told.Pinned,
			Digest: value(told.Digest), Home: value(told.Home), Temp: value(told.Temp), Runtime: value(told.Runtime)}
		if carried := told.Client; carried != nil {
			snapshot.Resources.Client = &client.TunnelExecutable{Path: carried.Path, SHA256: carried.Sha256}
		}
	}
	pushed, err := a.owner.Push(ctx, app.PushCommand{Counter: counter, Snapshot: snapshot})
	if err != nil {
		return nil, err
	}
	return answered(wire.ComputerDesktopFactsResponse{Applied: pushed.Applied})
}

func (a *adapter) enter(ctx context.Context, raw json.RawMessage) (*envelope.Outcome, error) {
	var request wire.ComputerDesktopEnterRequest
	if json.Unmarshal(raw, &request) != nil {
		return envelope.InvalidRequest()
	}
	entered, err := a.owner.Enter(ctx, app.EnterCommand{Operation: request.OperationId, Kind: app.Kind(request.Kind)})
	if err != nil {
		return nil, err
	}
	if entered.Admission == app.Conflict {
		return envelope.InvalidRequest()
	}
	return answered(wire.ComputerDesktopEnterResponse{Admission: string(entered.Admission)})
}

func (a *adapter) leave(ctx context.Context, raw json.RawMessage) (*envelope.Outcome, error) {
	var request wire.ComputerDesktopLeaveRequest
	if json.Unmarshal(raw, &request) != nil {
		return envelope.InvalidRequest()
	}
	if _, err := a.owner.Leave(ctx, app.LeaveCommand{Operation: request.OperationId}); err != nil {
		return nil, err
	}
	return answered(wire.Empty{})
}
