package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

const changed = connectiondomain.BindingChanged

func (s *Capability) progress(step connectiondomain.Step, outcome Status) {
	s.mu.lock()
	s.phase, s.outcome = step, outcome
	s.mu.unlock()
	s.move()
}

type workflow struct {
	connection *Capability
	owner      *begun
	ctx        context.Context
	command    ConnectCommand
	held       connector.Settings
	revision   uint64
	result     connectiondomain.Connected
}

func (w *workflow) run() {
	release := w.admit()
	if release == nil {
		return
	}
	defer w.connection.commanded(w.ctx)()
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

func (w *workflow) enter(step connectiondomain.Step) bool {
	w.connection.progress(step, 0)
	w.result.Step = step
	switch {
	case w.ctx.Err() != nil:
		w.result.Outcome = connectiondomain.Refused(connector.RefusedDisconnected)
	case w.connection.deps.Desktop.Facts().Closed:
		w.result.Outcome = connectiondomain.Refused(connector.RefusedAuthority)
	default:
		return true
	}
	switch step {
	case connectiondomain.StepConnecting:
		w.result.Step = connectiondomain.StepConnectAdmission
	case connectiondomain.StepKeySaved:
		w.result.Step = connectiondomain.StepKeyAdmission
	}
	return false
}

func (w *workflow) admit() func() {
	admission := connectiondomain.StepKeyAdmission
	if w.command.Key == nil {
		admission = connectiondomain.StepSavedConnection
	}
	if !w.enter(admission) {
		return nil
	}
	if w.command.AfterStops != nil && *w.command.AfterStops != w.owner.ownerStops {
		w.result.Outcome = connectiondomain.Refused(connector.RefusedDisconnected)
		return nil
	}
	w.connection.overtake()
	release, denied := w.connection.deps.Reservation.ReserveKeyChange(w.ctx)
	if release == nil {
		w.result.Outcome = connectiondomain.Outcome{Status: denied.Status, Code: denied.Code}
		return nil
	}
	return release
}

func (w *workflow) binding() connector.KeyBinding {
	return connector.KeyBinding{Revision: w.revision, ComputerID: w.command.ComputerID}
}

func (w *workflow) loadSettings() bool {
	origin := w.connection.deps.Records.Current(w.ctx)
	held, denial := connectiondomain.Admit(origin, w.binding(), w.command.TunnelID, w.command.Key, w.command.Recovery)
	if denial != "" {
		w.result.Outcome = connectiondomain.Refused(denial)
		if denial == connector.RefusedUnknown {
			w.result.Status = Unknown
		}
		return false
	}
	w.held = held
	return true
}

func (w *workflow) current() bool {
	origin := w.connection.deps.Records.Current(w.ctx)
	next, ok := connectiondomain.Follow(origin, w.binding(), w.held.Computer.Generation)
	if !ok {
		w.result.Outcome = connectiondomain.Outcome{Status: Refused, Code: changed}
		return false
	}
	w.held = next
	return true
}

func (w *workflow) discover() bool {
	if w.held.Connector.TunnelClient != nil || w.command.Recovery != nil {
		return true
	}
	if !w.enter(connectiondomain.StepDiscovery) {
		return false
	}
	published := w.connection.discover(w.ctx, w.held, w.command.Fixture)
	w.result.Outcome = connectiondomain.Outcome{Status: published.Status, Code: published.Code}
	if w.result.Status != Done || w.result.Code != "" {
		return false
	}
	if published.Document == nil {
		w.result.Outcome = connectiondomain.Outcome{Status: Unknown, Code: connectiondomain.CodeStep}
		return false
	}
	w.revision = published.Document.Count("revision")
	if !w.current() {
		return false
	}
	if w.held.Connector.TunnelClient == nil {
		w.result.Outcome = connectiondomain.Outcome{Status: Unknown, Code: connectiondomain.CodeStep}
		return false
	}
	return true
}

func (w *workflow) stopForReplacement() bool {
	if w.command.Key == nil || w.held.Connector.Runtime == nil {
		return true
	}
	if !w.current() || !w.enter(connectiondomain.StepStopping) {
		return false
	}
	halted := w.connection.stop(w.ctx, StopCommand{By: connectiondomain.Owner}, w.owner, &w.revision)
	if halted.Status != Done || halted.Code != "" {
		w.result.Outcome = halted.Outcome
		w.result.StopSettles = halted.Status == Unknown &&
			(halted.Code == string(connector.RefusedStopUnconfirmed) || halted.Code == client.TunnelEarlierClient)
		return false
	}
	if halted.revision == 0 {
		w.result.Outcome = connectiondomain.Outcome{Status: Unknown, Code: connectiondomain.CodeStep}
		return false
	}
	w.revision = halted.revision
	if !w.current() {
		return false
	}
	if w.held.Connector.Runtime != nil {
		w.result.Outcome = connectiondomain.Outcome{Status: Unknown, Code: connectiondomain.CodeStep}
		return false
	}
	return true
}

func (w *workflow) saveKey() bool {
	if w.command.Key == nil {
		return true
	}
	if !w.current() || !w.enter(connectiondomain.StepKeySaved) {
		return false
	}
	change := capability.KeyChange{
		Binding:  w.binding(),
		TunnelID: w.command.TunnelID,
		Key:      w.command.Key,
		Recovery: w.command.Recovery,
	}
	saved := w.connection.deps.Keys.Configure(context.WithoutCancel(w.ctx), change)
	w.result.Outcome, w.result.Recovery = connectiondomain.Outcome{Status: saved.Status, Code: saved.Code}, saved.Recovery
	if saved.Status != Done || saved.Code != "" {
		return false
	}
	w.revision = 0
	if saved.Document != nil {
		w.revision = saved.Document.Count("revision")
	}
	w.result.Step = connectiondomain.StepConnectAdmission
	if !w.current() {
		return false
	}
	if !connectiondomain.KeySaved(w.held, w.command.TunnelID) {
		w.result.Outcome, w.result.Step = connectiondomain.Outcome{Status: Unknown, Code: connectiondomain.CodeStep}, connectiondomain.StepKeySaved
		return false
	}
	return true
}

func (w *workflow) start() bool {
	c := connectiondomain.Connection{Saved: w.held, Process: w.connection.deps.Starts.State()}
	plan := c.PlanStart(w.connection.deps.BuildID, w.command.Key != nil)
	switch plan {
	case connectiondomain.Unresolved:
		w.result.Outcome = connectiondomain.Outcome{Status: Unknown, Code: string(connector.RefusedUnknown)}
		return false
	case connectiondomain.CheckRunning:
		return true
	}
	step := connectiondomain.StepConnecting
	if w.command.Key == nil {
		step = connectiondomain.StepSavedConnection
		if plan == connectiondomain.Repair {
			step = connectiondomain.StepRepair
		}
	}
	if !w.current() || !w.enter(step) {
		return false
	}
	answer := w.connection.run(w.owner, w.held.Connector.Runtime != nil, true)
	w.result.Outcome = answered(answer)
	return w.result.Status == Done && w.result.Code == ""
}

func (w *workflow) checkHealth() {
	check := connectiondomain.StepHealth
	if w.command.Key == nil {
		check = connectiondomain.StepSavedHealth
	}
	if !w.enter(check) {
		return
	}
	evidence := w.result.Evidence
	w.result.Attempt = nil
	w.result.Evidence = nil
	shown, read := w.connection.saved(w.ctx)
	c := connectiondomain.Connection{Saved: shown, Process: w.connection.deps.Starts.State()}
	if !read || !c.CanSample(w.connection.deps.BuildID, evidence) {
		w.result.Outcome = connectiondomain.Refused(connector.RefusedAppChanged)
		return
	}
	polling, code := w.connection.health(w.ctx, c.Process)
	if code != "" {
		w.result.Outcome = connectiondomain.Outcome{Status: Refused, Code: code}
		return
	}
	latest, read := w.connection.saved(w.ctx)
	if w.ctx.Err() != nil || !read || latest.Revision != shown.Revision ||
		!c.Accepts(w.connection.deps.Starts.State(), polling) {
		w.result.Outcome = connectiondomain.Refused(connector.RefusedAppChanged)
		return
	}
	polling.ComputerGeneration = shown.Computer.Generation
	w.result.Step, w.result.Polling, w.result.Outcome = connectiondomain.StepConnected, polling, connectiondomain.Outcome{Status: Done}
}
