package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ConnectCommand saves the tunnel and its key and starts the connector under the
// same hold. Recovery names the key change it means to settle, nil for none.
type ConnectCommand struct {
	TunnelID string
	Key      *connector.Secret
	Recovery *connector.KeyRecovery
}

// ConnectResult is its answer. The outcome is that of Step; every step before it
// is done. Recovery is what can still be settled of the key.
type ConnectResult struct {
	Outcome
	Step     Step
	Recovery *connector.KeyRecovery
}

// Connect runs both steps. A Stop withdraws the start, never a key change that
// was sent.
func (s *Service) Connect(ctx context.Context, command ConnectCommand) (*ConnectResult, error) {
	mine, done, begins := s.begin(ctx, true)
	if !begins {
		return &ConnectResult{Outcome: refused(connector.RefusedRunning), Step: KeyAdmission}, nil
	}
	result := s.connect(mine, command, done)
	s.finish(mine, result)
	return result, nil
}

func (s *Service) connect(mine *begun, command ConnectCommand, done func()) *ConnectResult {
	defer done()
	s.overtake()
	ctx := mine.ctx
	if s.deps.Desktop.Closed() {
		return &ConnectResult{Outcome: refused(connector.RefusedAuthority), Step: KeyAdmission}
	}
	release, denied := s.deps.Reservation.ReserveKeyChange(ctx)
	if release == nil {
		return &ConnectResult{Outcome: Outcome{Status: denied.Status, Code: denied.Code}, Step: KeyAdmission}
	}
	// The end of the command looks again, so it comes after the release.
	defer s.commanded(ctx)()
	defer release()

	kept := context.WithoutCancel(ctx)
	before, readable := s.record(kept)
	saved := s.deps.Keys.Configure(kept, capability.KeyChange(command))
	result := &ConnectResult{Outcome: Outcome{Status: saved.Status, Code: saved.Code}, Step: KeySaved, Recovery: saved.Recovery}
	if saved.Status != Done {
		return result
	}
	held, shown := s.record(kept)
	if !shown || held.Connector.TunnelID == nil || *held.Connector.TunnelID != command.TunnelID ||
		held.Connector.Credential != connector.CredentialStored {
		result.Outcome = Outcome{Status: Unknown, Code: codeStep}
		return result
	}
	// Under one hold nothing else may change what the connector serves; a start
	// over another Computer than the one the owner saw is refused all the same.
	if !readable || held.Computer.Generation != before.Computer.Generation || ctx.Err() != nil || s.deps.Desktop.Closed() {
		result.Outcome, result.Step = refused(connector.RefusedAuthority), connectAdmission
		return result
	}
	answer := s.run(mine, false, true)
	result.Outcome, result.Step = answered(answer), connecting
	if result.Status == Done && result.Code == "" {
		result.Step = Connected
	}
	return result
}

// Only the connection step can be settled by a Stop. A failed key write
// keeps its own outcome even when the runtime is known to have ended.
func (s *Service) finish(mine *begun, result *ConnectResult) {
	if result.Step == connecting || result.Step == Connected {
		result.Outcome = s.final(mine, result.Outcome)
	}
	if result.Status == Done && result.Step != Connected {
		result.Outcome, result.Step = Outcome{Status: Unknown, Code: codeStep}, connecting
	}
	if result.Status == Refused && result.Step == connecting && (result.Code == "SETTINGS_WRITE_FAILED" || result.Code == "SETTINGS_NOT_SAVED") {
		result.Code = "SETTINGS_NOT_SAVED_KEY_SAVED"
	}
}

// Step is where saving and connecting ended.
type Step string

// record is the connector record of the shown document.
func (s *Service) record(ctx context.Context) (connector.Settings, bool) {
	shown := s.deps.Records.Current(ctx)
	if shown == nil {
		return connector.Settings{}, false
	}
	held, err := settings.Held(shown)
	return held, err == nil
}
