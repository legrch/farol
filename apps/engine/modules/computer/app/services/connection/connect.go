package connection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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

// ConnectResult names the last step reached. Recovery is what can still be
// settled of the key. Polling is local evidence only.
type ConnectResult struct {
	Outcome
	Step     Step
	Recovery *connector.KeyRecovery
	Polling  *Polling
}

// Effects records what this command did, even when a later health check failed.
// A saved key used without a write leaves the credential effect unstarted.
type Effects struct {
	Credentials         string
	Connection          string
	RecoveryDisposition string
}

func (r ConnectResult) Effects() Effects {
	credentials, connection := r.effects()
	disposition := "cleared"
	if credentials == "not-started" {
		disposition = "kept"
	} else if r.Recovery != nil {
		disposition = "held"
	}
	return Effects{Credentials: credentials, Connection: connection, RecoveryDisposition: disposition}
}

func (r ConnectResult) effects() (credentials, connection string) {
	const idle = "not-started"
	failure := "unknown"
	if r.Status == Refused {
		failure = "refused"
	}
	switch r.Step {
	case KeySaved:
		return failure, idle
	case connectAdmission:
		return "saved", idle
	case connecting:
		return "saved", failure
	case savedConnection, repair:
		return idle, failure
	case health, Connected:
		return "saved", "connected"
	case savedHealth, savedComplete:
		return idle, "connected"
	default:
		return idle, idle
	}
}

// Connect holds a single intention through its final check. A Stop withdraws the
// remaining steps, never a key change already sent.
func (s *Service) Connect(ctx context.Context, command ConnectCommand) (*ConnectResult, error) {
	mine, done, begins := s.begin(ctx, true)
	if !begins {
		return &ConnectResult{Outcome: refused(connector.RefusedRunning), Step: KeyAdmission}, nil
	}

	defer done()
	steps := workflow{
		service: s, owner: mine, ctx: mine.ctx,
		command: command, revision: command.Revision,
	}
	steps.run()
	result := &steps.result
	if result.Step == connecting || result.Step == savedConnection || result.Step == repair {
		result.Evidence = nil
	}
	result.finish()
	s.progress(result.Step, result.Status)
	if result.Step == Connected && command.Key == nil {
		result.Step = savedComplete
	}
	return result, nil
}

// finish classifies the answer before observers and effects read it. A refused
// write proves nothing was saved by that write. Other uncertain codes cannot
// establish a refusal, even when start admission refused the request.
func (r *ConnectResult) finish() {
	if r.Status == Done && r.Step != Connected {
		r.Outcome = Outcome{Status: Unknown, Code: codeStep}
	}
	if r.Status != Refused {
		return
	}
	switch r.Code {
	case "SETTINGS_WRITE_FAILED", "SETTINGS_NOT_SAVED":
		if r.Step == connecting {
			r.Code = "SETTINGS_NOT_SAVED_KEY_SAVED"
		} else {
			r.Code = "SETTINGS_NOT_SAVED"
		}
	case string(connector.RefusedStopUnconfirmed), client.TunnelEarlierClient, string(connector.RefusedUnknown),
		string(connector.RefusedAppUnknown), "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", codeStep:
		r.Status = Unknown
	}
}

// Step is where saving and connecting ended.
type Step string

func currentRuntime(held connector.Settings, process connector.Process, build string) bool {
	return process.Running && held.Connector.TunnelClient != nil && held.Connector.TunnelID != nil && held.Connector.Credential == connector.CredentialStored && connector.AdmitHealth(held, build, process.Runtime) == nil
}

func (s *Service) discover(ctx context.Context, held connector.Settings, fixture string) connector.Recorded {
	if err := connector.AdmitClient(held, false); err != nil {
		return connector.Recorded{Status: Refused, Code: err.Error()}
	}
	// The fixture is a path the desktop already selected for an isolated test.
	// It cannot override the executable pinned by this build.
	selection := tunnel.Selection{Expected: s.deps.Build.Shipped(), Path: fixture}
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
		return connector.Recorded{Status: Unknown, Code: codeStep}
	}
	if found == nil {
		return connector.Recorded{Status: Unknown, Code: codeStep}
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

func (s *Service) health(ctx context.Context, process connector.Process) (*Polling, string) {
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
	return &Polling{Runtime: process.Runtime, Binding: process.Session.Binding, State: state, ObservedAtMillis: at}, ""
}
