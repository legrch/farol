package connection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
func (s *Service) Connect(ctx context.Context, command ConnectCommand) (*domain.Connected, error) {
	mine, done, begins := s.begin(ctx, true)
	if !begins {
		return &domain.Connected{Outcome: domain.Refused(connector.RefusedRunning), Step: domain.StepKeyAdmission}, nil
	}

	defer done()
	steps := workflow{
		service: s, owner: mine, ctx: mine.ctx,
		command: command, revision: command.Revision,
	}
	steps.run()
	result := &steps.result
	if result.Step == domain.StepConnecting || result.Step == domain.StepSavedConnection || result.Step == domain.StepRepair {
		result.Evidence = nil
	}
	result.Finish()
	s.progress(result.Step, result.Status)
	if result.Step == domain.StepConnected && command.Key == nil {
		result.Step = domain.StepSavedComplete
	}
	return result, nil
}

func (s *Service) discover(ctx context.Context, held connector.Settings, fixture string) connector.Recorded {
	if err := connector.AdmitClient(held, false); err != nil {
		return connector.Recorded{Status: Refused, Code: err.Error()}
	}
	// The fixture is a path the desktop already selected for an isolated test.
	// It cannot override the executable pinned by this build.
	selection := tunnel.Selection{Expected: s.deps.Build.Facts().Shipped(), Path: fixture}
	if selection.Expected != nil {
		selection.Path = selection.Expected.Path
	}
	if selection.Path == "" || selection.Path == "invalid" {
		return connector.Recorded{Status: Refused, Code: "TUNNEL_CLIENT_SELECTION_INVALID"}
	}
	found, err := s.deps.Discovery.Probe(ctx, selection)
	if err != nil {
		var classified *failure.Error
		if errors.As(err, &classified) {
			if classified.Kind() == failure.Unknown {
				return connector.Recorded{Status: Unknown, Code: classified.Code()}
			}
			return connector.Recorded{Status: Refused, Code: classified.Code()}
		}
		return connector.Recorded{Status: Unknown, Code: domain.CodeStep}
	}
	if found == nil {
		return connector.Recorded{Status: Unknown, Code: domain.CodeStep}
	}
	if ctx.Err() != nil {
		return connector.Recorded{Status: Refused, Code: string(connector.RefusedDisconnected)}
	}
	if err := connector.AdmitClient(held, s.deps.Starts.State().Running); err != nil {
		return connector.Recorded{Status: Refused, Code: err.Error()}
	}
	chosen := connector.ClientSelection{
		ExecutablePath:   found.Executable.Path,
		ExecutableSHA256: found.Executable.SHA256,
		Version:          found.Version,
		Protocol:         "openai-tunnel-client/v1",
	}
	return s.deps.Clients.SaveClient(ctx, chosen, held.Revision)
}

func (s *Service) health(ctx context.Context, process connector.Process) (*domain.Polling, string) {
	sample, code := s.deps.Health.SampleHealth(ctx, process.Runtime)
	if code != "" {
		return nil, code
	}
	if sample == nil || sample.RuntimeGeneration != process.Runtime || ctx.Err() != nil {
		return nil, string(connector.RefusedAppChanged)
	}
	state, at, err := s.deps.Counters.ReadPolling(ctx, process.Session.Binding, sample)
	if err != nil {
		return nil, "CONNECTOR_POLLING_EXPIRED"
	}
	return &domain.Polling{Runtime: process.Runtime, Binding: process.Session.Binding, State: state, ObservedAtMillis: at}, ""
}
