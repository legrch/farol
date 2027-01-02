package connection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// ConnectCommand saves the tunnel and its key and starts the connector under the
// same hold. Recovery names the key change it means to settle, nil for none.
type ConnectCommand struct {
	TunnelID string
	Key      *connector.Secret
	Recovery *connector.KeyRecovery
	// Revision and ComputerID identify the settings shown when the owner clicked.
	Revision   uint64
	ComputerID string
	AfterStops *uint64
	Fixture    string
}

// Connect holds a single intention through its final check. A Stop withdraws the
// remaining steps, never a key change already sent.
func (s *Capability) Connect(ctx context.Context, cmd ConnectCommand) connection.Connected {
	mine, done, begins := s.begin(ctx, true)
	if !begins {
		return connection.Connected{
			Outcome: connection.Refused(domain.ErrConnectorRunning),
			Step:    connection.StepKeyAdmission,
		}
	}

	defer done()
	steps := workflow{
		connection: s,
		owner:      mine,
		ctx:        mine.ctx,
		command:    cmd,
		revision:   cmd.Revision,
	}
	steps.run()
	result := &steps.result
	if result.Step == connection.StepConnecting || result.Step == connection.StepSavedConnection || result.Step == connection.StepRepair {
		result.Evidence = nil
	}
	result.Finish()
	s.progress(result.Step, result.Status)
	if result.Step == connection.StepConnected && cmd.Key == nil {
		result.Step = connection.StepSavedComplete
	}
	return *result
}

func (s *Capability) discover(ctx context.Context, held connector.Settings, fixture string) connector.Recorded {
	if err := connector.AdmitClient(held, false); err != nil {
		return connector.Recorded{
			Status: Refused,
			Code:   err.Error(),
		}
	}
	// The fixture is a path the desktop already selected for an isolated test.
	// It cannot override the executable pinned by this build.
	selection := tunnel.Selection{
		Expected: s.deps.Build.Facts().Shipped(),
		Path:     fixture,
	}
	if selection.Expected != nil {
		selection.Path = selection.Expected.Path
	}
	if selection.Path == "" || selection.Path == "invalid" {
		return connector.Recorded{
			Status: Refused,
			Code:   "TUNNEL_CLIENT_SELECTION_INVALID",
		}
	}
	found, err := s.deps.Discovery.Probe(ctx, selection)
	if err != nil {
		var classified *failure.Error
		if errors.As(err, &classified) {
			if classified.Kind() == failure.Unknown {
				return connector.Recorded{
					Status: Unknown,
					Code:   classified.Code(),
				}
			}
			return connector.Recorded{
				Status: Refused,
				Code:   classified.Code(),
			}
		}
		return connector.Recorded{
			Status: Unknown,
			Code:   connection.CodeStep,
		}
	}
	if found == nil {
		return connector.Recorded{
			Status: Unknown,
			Code:   connection.CodeStep,
		}
	}
	if ctx.Err() != nil {
		return connector.Recorded{
			Status: Refused,
			Code:   string(domain.ErrConnectorDisconnected),
		}
	}
	if err := connector.AdmitClient(held, s.deps.Starts.State().Running); err != nil {
		return connector.Recorded{
			Status: Refused,
			Code:   err.Error(),
		}
	}
	chosen := connector.ClientSelection{
		ExecutablePath:   found.Executable.Path,
		ExecutableSHA256: found.Executable.SHA256,
		Version:          found.Version,
		Protocol:         "openai-tunnel-client/v1",
	}
	// Discovery is admitted only over the revision the probe began on.
	return s.deps.Clients.Record(ctx, request.Client(chosen, s.deps.Now()).Over(held.Revision))
}

func (s *Capability) health(ctx context.Context, process connector.Process) (*connection.Polling, string) {
	result := s.deps.Health.SampleHealth(ctx, process.Runtime)
	sample := result.Polling
	if result.Code != "" {
		return nil, result.Code
	}
	if sample == nil || sample.RuntimeGeneration != process.Runtime || ctx.Err() != nil {
		return nil, string(domain.ErrConnectorAppChanged)
	}
	read, err := s.deps.Counters.Polling(ctx, capabilityport.ConnectionPollingParams{
		Binding:           process.Session.Binding,
		Cycles:            sample.Cycles,
		Failures:          sample.Errors,
		LastSuccessMillis: sample.LastSuccessMillis,
	})
	if err != nil {
		return nil, "CONNECTOR_POLLING_EXPIRED"
	}
	return &connection.Polling{
		Runtime:          process.Runtime,
		Binding:          process.Session.Binding,
		State:            read.State,
		ObservedAtMillis: read.ObservedAtMillis,
	}, ""
}
