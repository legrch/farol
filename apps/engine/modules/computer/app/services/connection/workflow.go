package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	discovery       Step = "discovery"
	stopping        Step = "stop"
	savedConnection Step = "saved-connection"
	repair          Step = "repair"
	savedHealth     Step = "saved-health"
	savedComplete   Step = "saved-complete"
	health          Step = "health"
	changed              = "CONNECTOR_SETUP_BINDING_CHANGED"
)

// Polling holds the local observation of the runtime that passed the check.
type Polling struct {
	ComputerGeneration uint64
	Runtime            string
	Binding            wire.Binding
	State              string
	ObservedAtMillis   uint64
}

func (s *Service) progress(step Step, outcome Status) {
	s.mu.lock()
	s.phase, s.outcome = step, outcome
	s.mu.unlock()
	s.move()
}

type workflow struct {
	service  *Service
	owner    *begun
	ctx      context.Context
	command  ConnectCommand
	held     connector.Settings
	revision uint64
	result   ConnectResult
}

func (w *workflow) run() {
	release := w.admit()
	if release == nil {
		return
	}
	defer w.service.commanded(w.ctx)()
	defer release()

	if !w.loadSettings() {
		return
	}
	if !w.discover() {
		return
	}
	if !w.stopForReplacement() {
		return
	}
	if !w.saveKey() {
		return
	}
	if !w.start() {
		return
	}
	w.checkHealth()
}

func (w *workflow) enter(step Step) bool {
	w.service.progress(step, 0)
	w.result.Step = step
	switch {
	case w.ctx.Err() != nil:
		w.result.Outcome = refused(connector.RefusedDisconnected)
	case w.service.deps.Desktop.Closed():
		w.result.Outcome = refused(connector.RefusedAuthority)
	default:
		return true
	}
	switch step {
	case connecting:
		w.result.Step = connectAdmission
	case KeySaved:
		w.result.Step = KeyAdmission
	}
	return false
}

func (w *workflow) admit() func() {
	admission := KeyAdmission
	if w.command.Key == nil {
		admission = savedConnection
	}
	if !w.enter(admission) {
		return nil
	}
	if w.command.AfterStops != nil && *w.command.AfterStops != w.owner.ownerStops {
		w.result.Outcome = refused(connector.RefusedDisconnected)
		return nil
	}
	w.service.overtake()
	release, denied := w.service.deps.Reservation.ReserveKeyChange(w.ctx)
	if release == nil {
		w.result.Outcome = Outcome{Status: denied.Status, Code: denied.Code}
		return nil
	}
	return release
}

func (w *workflow) loadSettings() bool {
	origin := w.service.deps.Records.Current(w.ctx)
	if origin == nil || w.revision == 0 || w.command.ComputerID == "" || origin.Text("computer.computerId") != w.command.ComputerID {
		w.result.Outcome = Outcome{Status: Refused, Code: changed}
		return false
	}
	held, err := settings.Held(origin)
	if err != nil || held.Revision != w.revision || !connector.ValidTunnelID(w.command.TunnelID) ||
		w.command.Key != nil && !w.command.Key.Valid() ||
		w.command.Key == nil && (w.command.Recovery != nil || held.Connector.TunnelID == nil || *held.Connector.TunnelID != w.command.TunnelID) {
		w.result.Outcome = Outcome{Status: Refused, Code: changed}
		return false
	}

	w.held = held
	if held.Uncertain() && w.command.Recovery == nil {
		w.result.Outcome = Outcome{Status: Unknown, Code: string(connector.RefusedUnknown)}
		return false
	}
	if w.command.Key == nil && held.Connector.Credential != connector.CredentialStored {
		w.result.Outcome = refused(connector.RefusedCredential)
		return false
	}
	if named := w.command.Recovery; named != nil && (!held.CredentialFenced() || named.Revision != w.revision || named.Generation != held.Connector.Generation) {
		w.result.Outcome = Outcome{Status: Refused, Code: "CONNECTOR_RECOVERY_STALE"}
		return false
	}
	return true
}

// Only this command's published revisions may advance the window's view.
func (w *workflow) current() bool {
	origin := w.service.deps.Records.Current(w.ctx)
	if origin == nil || origin.Count("revision") != w.revision || origin.Text("computer.computerId") != w.command.ComputerID {
		w.result.Outcome = Outcome{Status: Refused, Code: changed}
		return false
	}
	next, err := settings.Held(origin)
	if err != nil || next.Computer.Generation != w.held.Computer.Generation {
		w.result.Outcome = Outcome{Status: Refused, Code: changed}
		return false
	}
	w.held = next
	return true
}

func (w *workflow) discover() bool {
	if w.held.Connector.TunnelClient != nil || w.command.Recovery != nil {
		return true
	}
	if !w.enter(discovery) {
		return false
	}
	published := w.service.discover(w.ctx, w.held, w.command.Fixture)
	w.result.Outcome = Outcome{Status: published.Status, Code: published.Code}
	if w.result.Status != Done || w.result.Code != "" {
		return false
	}
	if published.Document == nil {
		w.result.Outcome = Outcome{Status: Unknown, Code: codeStep}
		return false
	}
	w.revision = published.Document.Count("revision")
	if !w.current() {
		return false
	}
	if w.held.Connector.TunnelClient == nil {
		w.result.Outcome = Outcome{Status: Unknown, Code: codeStep}
		return false
	}
	return true
}

func (w *workflow) stopForReplacement() bool {
	if w.command.Key == nil || w.held.Connector.Runtime == nil {
		return true
	}
	if !w.current() || !w.enter(stopping) {
		return false
	}
	halted := w.service.stop(w.ctx, StopCommand{By: Owner}, w.owner, &w.revision)
	if halted.Status != Done || halted.Code != "" {
		w.result.Outcome = halted.Outcome
		w.result.StopSettles = halted.Status == Unknown &&
			(halted.Code == string(connector.RefusedStopUnconfirmed) || halted.Code == client.TunnelEarlierClient)
		return false
	}
	if halted.revision == 0 {
		w.result.Outcome = Outcome{Status: Unknown, Code: codeStep}
		return false
	}
	w.revision = halted.revision
	if !w.current() {
		return false
	}
	if w.held.Connector.Runtime != nil {
		w.result.Outcome = Outcome{Status: Unknown, Code: codeStep}
		return false
	}
	return true
}

func (w *workflow) saveKey() bool {
	if w.command.Key == nil {
		return true
	}
	if !w.current() || !w.enter(KeySaved) {
		return false
	}
	change := capability.KeyChange{
		Binding:  connector.KeyBinding{Revision: w.revision, ComputerID: w.command.ComputerID},
		TunnelID: w.command.TunnelID,
		Key:      w.command.Key,
		Recovery: w.command.Recovery,
	}
	saved := w.service.deps.Keys.Configure(context.WithoutCancel(w.ctx), change)
	w.result.Outcome, w.result.Recovery = Outcome{Status: saved.Status, Code: saved.Code}, saved.Recovery
	if saved.Status != Done || saved.Code != "" {
		return false
	}
	w.revision = saved.Revision
	w.result.Step = connectAdmission
	if !w.current() {
		return false
	}
	if w.held.Connector.TunnelID == nil || *w.held.Connector.TunnelID != w.command.TunnelID ||
		w.held.Connector.Credential != connector.CredentialStored {
		w.result.Outcome, w.result.Step = Outcome{Status: Unknown, Code: codeStep}, KeySaved
		return false
	}
	return true
}

func (w *workflow) start() bool {
	process := w.service.deps.Starts.State()
	if process.Unresolved || w.held.Connector.Runtime != nil && w.held.Connector.Runtime.State == connector.RuntimeUnknown {
		w.result.Outcome = Outcome{Status: Unknown, Code: string(connector.RefusedUnknown)}
		return false
	}

	if w.command.Key == nil && currentRuntime(w.held, process, w.service.deps.BuildID) {
		return true
	}
	step := connecting
	if w.command.Key == nil {
		step = savedConnection
		if w.held.Connector.Runtime != nil {
			step = repair
		}
	}
	if !w.current() || !w.enter(step) {
		return false
	}
	answer := w.service.run(w.owner, w.held.Connector.Runtime != nil, true)
	w.result.Outcome = answered(answer)
	if w.result.Status != Done || w.result.Code != "" {
		if w.result.Status == Refused && step == connecting && (w.result.Code == "SETTINGS_WRITE_FAILED" || w.result.Code == "SETTINGS_NOT_SAVED") {
			w.result.Code = "SETTINGS_NOT_SAVED_KEY_SAVED"
		}
		return false
	}
	return true
}

func (w *workflow) checkHealth() {
	check := health
	if w.command.Key == nil {
		check = savedHealth
	}
	if !w.enter(check) {
		return
	}
	evidence := w.result.Evidence
	w.result.Attempt = nil
	w.result.Evidence = nil
	shown, read := w.service.saved(w.ctx)
	process := w.service.deps.Starts.State()
	if !read || !currentRuntime(shown, process, w.service.deps.BuildID) || !process.Session.Open ||
		evidence != nil && evidence.RuntimeGeneration != process.Runtime {
		w.result.Outcome = refused(connector.RefusedAppChanged)
		return
	}
	polling, code := w.service.health(w.ctx, process)
	if code != "" {
		w.result.Outcome = Outcome{Status: Refused, Code: code}
		if code == string(connector.RefusedUnknown) || code == codeStep {
			w.result.Status = Unknown
		}
		return
	}
	latest, read := w.service.saved(w.ctx)
	if w.ctx.Err() != nil || !read || latest.Revision != shown.Revision ||
		process != w.service.deps.Starts.State() || polling == nil || polling.Binding != process.Session.Binding {
		w.result.Outcome = refused(connector.RefusedAppChanged)
		return
	}
	polling.ComputerGeneration = shown.Computer.Generation
	w.result.Step, w.result.Polling, w.result.Outcome = Connected, polling, Outcome{Status: Done}
}
