package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

const changed = connection.BindingChanged

func (s *Capability) progress(step connection.Step, outcome Status) {
	s.mu.Lock()
	s.phase, s.outcome = step, outcome
	s.mu.Unlock()
	s.move()
}

type workflow struct {
	connection *Capability
	owner      *begun
	ctx        context.Context
	command    ConnectCommand
	held       connector.Settings
	revision   uint64
	result     connection.Connected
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

func (w *workflow) enter(step connection.Step) bool {
	w.connection.progress(step, 0)
	w.result.Step = step
	switch {
	case w.ctx.Err() != nil:
		w.result.Outcome = connection.Refused(domain.ErrConnectorDisconnected)
	case w.connection.deps.Desktop.Facts().Closed:
		w.result.Outcome = connection.Refused(domain.ErrConnectorAuthority)
	default:
		return true
	}
	switch step {
	case connection.StepConnecting:
		w.result.Step = connection.StepConnectAdmission
	case connection.StepKeySaved:
		w.result.Step = connection.StepKeyAdmission
	}
	return false
}

func (w *workflow) admit() func() {
	admission := connection.StepKeyAdmission
	if w.command.Key == nil {
		admission = connection.StepSavedConnection
	}
	if !w.enter(admission) {
		return nil
	}
	if w.command.AfterStops != nil && *w.command.AfterStops != w.owner.ownerStops {
		w.result.Outcome = connection.Refused(domain.ErrConnectorDisconnected)
		return nil
	}
	w.connection.overtake()
	reservation := w.connection.deps.Reservation.ReserveKeyChange(w.ctx)
	if reservation.Release == nil {
		w.result.Outcome = connection.Outcome{
			Status: reservation.Recorded.Status,
			Code:   reservation.Recorded.Code,
		}
		return nil
	}
	return reservation.Release
}

func (w *workflow) binding() connector.KeyBinding {
	return connector.KeyBinding{
		Revision:   w.revision,
		ComputerID: w.command.ComputerID,
	}
}

func (w *workflow) loadSettings() bool {
	origin := w.connection.deps.Records.Current(w.ctx)
	held, denial := connection.Admit(origin, w.binding(), w.command.TunnelID, w.command.Key, w.command.Recovery)
	if denial != "" {
		w.result.Outcome = connection.Refused(denial)
		if denial == domain.ErrConnectorUnknown {
			w.result.Status = Unknown
		}
		return false
	}
	w.held = held
	return true
}

func (w *workflow) current() bool {
	origin := w.connection.deps.Records.Current(w.ctx)
	next, ok := connection.Follow(origin, w.binding(), w.held.Computer.Generation)
	if !ok {
		w.result.Outcome = connection.Outcome{
			Status: Refused,
			Code:   changed,
		}
		return false
	}
	w.held = next
	return true
}

func (w *workflow) discover() bool {
	if w.held.Connector.TunnelClient != nil || w.command.Recovery != nil {
		return true
	}
	if !w.enter(connection.StepDiscovery) {
		return false
	}
	published := w.connection.discover(w.ctx, w.held, w.command.Fixture)
	w.result.Outcome = connection.Outcome{
		Status: published.Status,
		Code:   published.Code,
	}
	if w.result.Status != Done || w.result.Code != "" {
		return false
	}
	if published.Document == nil {
		w.result.Outcome = connection.Outcome{
			Status: Unknown,
			Code:   connection.CodeStep,
		}
		return false
	}
	w.revision = published.Document.Count("revision")
	if !w.current() {
		return false
	}
	if w.held.Connector.TunnelClient == nil {
		w.result.Outcome = connection.Outcome{
			Status: Unknown,
			Code:   connection.CodeStep,
		}
		return false
	}
	return true
}

func (w *workflow) stopForReplacement() bool {
	if w.command.Key == nil || w.held.Connector.Runtime == nil {
		return true
	}
	if !w.current() || !w.enter(connection.StepStopping) {
		return false
	}
	halted := w.connection.stop(w.ctx, StopCommand{By: connection.Owner}, w.owner, &w.revision)
	if halted.Status != Done || halted.Code != "" {
		w.result.Outcome = halted.Outcome
		w.result.StopSettles = halted.Status == Unknown &&
			(halted.Code == string(domain.ErrConnectorStopUnconfirmed) || halted.Code == clientport.TunnelEarlierClient)
		return false
	}
	if halted.revision == 0 {
		w.result.Outcome = connection.Outcome{
			Status: Unknown,
			Code:   connection.CodeStep,
		}
		return false
	}
	w.revision = halted.revision
	if !w.current() {
		return false
	}
	if w.held.Connector.Runtime != nil {
		w.result.Outcome = connection.Outcome{
			Status: Unknown,
			Code:   connection.CodeStep,
		}
		return false
	}
	return true
}

func (w *workflow) saveKey() bool {
	if w.command.Key == nil {
		return true
	}
	if !w.current() || !w.enter(connection.StepKeySaved) {
		return false
	}
	change := capabilityport.KeyChange{
		Binding:  w.binding(),
		TunnelID: w.command.TunnelID,
		Key:      w.command.Key,
		Recovery: w.command.Recovery,
	}
	saved := w.connection.deps.Keys.Configure(context.WithoutCancel(w.ctx), change)
	w.result.Outcome, w.result.Recovery = connection.Outcome{
		Status: saved.Status,
		Code:   saved.Code,
	}, saved.Recovery
	if saved.Status != Done || saved.Code != "" {
		return false
	}
	w.revision = 0
	if saved.Document != nil {
		w.revision = saved.Document.Count("revision")
	}
	w.result.Step = connection.StepConnectAdmission
	if !w.current() {
		return false
	}
	if !connection.KeySaved(w.held, w.command.TunnelID) {
		w.result.Outcome, w.result.Step = connection.Outcome{
			Status: Unknown,
			Code:   connection.CodeStep,
		}, connection.StepKeySaved
		return false
	}
	return true
}

func (w *workflow) start() bool {
	c := connection.Connection{
		Saved:   w.held,
		Process: w.connection.deps.Starts.State(),
	}
	plan := c.PlanStart(w.connection.deps.BuildID, w.command.Key != nil)
	switch plan {
	case connection.Unresolved:
		w.result.Outcome = connection.Outcome{
			Status: Unknown,
			Code:   string(domain.ErrConnectorUnknown),
		}
		return false
	case connection.CheckRunning:
		return true
	}
	step := connection.StepConnecting
	if w.command.Key == nil {
		step = connection.StepSavedConnection
		if plan == connection.Repair {
			step = connection.StepRepair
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
	check := connection.StepHealth
	if w.command.Key == nil {
		check = connection.StepSavedHealth
	}
	if !w.enter(check) {
		return
	}
	evidence := w.result.Evidence
	w.result.Attempt = nil
	w.result.Evidence = nil
	shown, read := w.connection.saved(w.ctx)
	c := connection.Connection{
		Saved:   shown,
		Process: w.connection.deps.Starts.State(),
	}
	if !read || !c.CanSample(w.connection.deps.BuildID, evidence) {
		w.result.Outcome = connection.Refused(domain.ErrConnectorAppChanged)
		return
	}
	polling, code := w.connection.health(w.ctx, c.Process)
	if code != "" {
		w.result.Outcome = connection.Outcome{
			Status: Refused,
			Code:   code,
		}
		return
	}
	latest, read := w.connection.saved(w.ctx)
	if w.ctx.Err() != nil || !read || latest.Revision != shown.Revision ||
		!c.Accepts(w.connection.deps.Starts.State(), polling) {
		w.result.Outcome = connection.Refused(domain.ErrConnectorAppChanged)
		return
	}
	polling.ComputerGeneration = shown.Computer.Generation
	w.result.Step, w.result.Polling, w.result.Outcome = connection.StepConnected, polling, connection.Outcome{Status: Done}
}
