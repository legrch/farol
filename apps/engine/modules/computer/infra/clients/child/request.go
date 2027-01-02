//go:build darwin || linux

package child

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
)

// Greet makes the handshake of this build.
func (e *engine) Greet(ctx context.Context) (clientport.EngineIdentity, error) {
	none := clientport.EngineIdentity{}
	response, err := e.call(ctx, "core.handshake", "", wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       e.buildID,
		ProfileId:     unstated,
	})
	if err != nil {
		return none, err
	}
	if response.Error != nil {
		kind := failure.Refused
		switch response.Error.Message {
		case "STARTUP_UNCONFIRMED", string(profile.CleanupUnknown):
			kind = failure.Unknown
		}
		return none, failure.New(kind, response.Error.Message)
	}
	var identity wire.Identity
	if response.Result == nil || response.Result.Status != "ok" || wire.Validate("Identity", response.Result.Data) != nil ||
		json.Unmarshal(response.Result.Data, &identity) != nil || identity.BuildId != e.buildID ||
		identity.ProtocolMajor != wire.ProtocolMajor || identity.ProtocolMinor != wire.ProtocolMinor ||
		response.Result.Context != (wire.Context{
			ProfileId:         identity.ProfileId,
			BackendGeneration: identity.BackendGeneration,
		}) {
		return none, failure.New(failure.Refused, codeAnswer)
	}
	e.context = &response.Result.Context
	return clientport.EngineIdentity{
		ProfileID: identity.ProfileId,
		BuildID:   identity.BuildId,
	}, nil
}

// Prepare makes, once each, the requests that the desktop's launch makes before
// a start: the task registry, the one recovery of the tasks' contexts, the saved
// settings and, over them, whether a key is saved. What came of each is not
// judged here. Whether the connector may start is the engine's to say when it is
// asked: a registry that is not open, for one, holds no start back. Only a
// request without an answer fails.
func (e *engine) Prepare(ctx context.Context) error {
	for _, step := range []struct {
		method string
		body   any
	}{
		{"task.registry.open", wire.Empty{}},
		{"task.context.recover", wire.Empty{}},
		{"computer.settings.document.publish", wire.SettingsDocumentPublish{}},
		{"computer.custody.settle", wire.Empty{}},
	} {
		if _, err := e.call(ctx, step.method, profile.NewID(), step.body); err != nil {
			return err
		}
	}
	return nil
}

func (e *engine) Tell(ctx context.Context, facts clientport.HostFacts) error {
	e.told++
	resources := wire.ComputerDesktopResources{
		Executable: e.command.Path,
		Directory:  filepath.Dir(e.command.Path),
		Home:       &facts.Home,
		Temp:       &e.temp,
	}
	if named := facts.Tunnel; named != nil {
		resources.Client = &wire.ComputerTunnelExecutable{
			Path:   named.Path,
			Sha256: named.SHA256,
		}
	}
	var answer wire.ComputerDesktopFactsResponse
	if err := e.ask(ctx, "computer.desktop.facts", wire.ComputerDesktopFactsRequest{
		Counter:   strconv.Itoa(e.told),
		Quit:      facts.Quitting,
		Fresh:     true,
		Resources: &resources,
	}, "ComputerDesktopFactsResponse", &answer); err != nil {
		return err
	}
	if !answer.Applied {
		return failure.New(failure.Unknown, codeAnswer)
	}
	return nil
}

// Connect makes the first start of this host. The engine withdraws the checks of
// the folders that are gone before it, and where that is not settled it starts
// nothing and answers why.
func (e *engine) Connect(ctx context.Context) error {
	var answer wire.ComputerConnectorStarted
	if err := e.ask(ctx, "computer.connector.start", wire.ComputerConnectorStart{Kind: "launch"}, "ComputerConnectorStarted", &answer); err != nil {
		return err
	}
	return ended(answer.Status, answer.Code)
}

// Disconnect is the Stop of a Quit.
func (e *engine) Disconnect(ctx context.Context, until time.Time) error {
	deadline := strconv.FormatInt(until.UnixMilli(), 10)
	var answer wire.ComputerConnectorStopped
	if err := e.ask(ctx, "computer.connector.stop", wire.ComputerConnectorStop{
		Kind:           "quit",
		DeadlineMillis: &deadline,
	}, "ComputerConnectorStopped", &answer); err != nil {
		return err
	}
	return ended(answer.Status, answer.Code)
}

// Flush is the closing flush of the operations log. The host records nothing of
// its own there, so it sends no counts.
func (e *engine) Flush(ctx context.Context) error {
	closing := true
	// The log names a writer by the time it began and a random ID.
	writer := pad(time.Now().UnixMilli()) + "-" + e.nonce
	_, err := e.done(ctx, "operation.log.flush", "", wire.OperationLogFlushRequest{
		Writer:  writer,
		Closing: &closing,
	})
	return err
}

// Drain closes the fresh session.
func (e *engine) Drain(ctx context.Context) error {
	var answer wire.CoreFreshClosed
	if err := e.ask(ctx, "core.fresh.close", wire.CoreFreshClose{}, "CoreFreshClosed", &answer); err != nil {
		return err
	}
	if !answer.Drained {
		return failure.New(failure.Unknown, codeAnswer)
	}
	return nil
}
