package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

const changed = domain.BindingChanged

func (s *Service) progress(step domain.Step, outcome Status) {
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
	result   domain.Connected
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

func (w *workflow) enter(step domain.Step) bool {
	w.service.progress(step, 0)
	w.result.Step = step
	switch {
	case w.ctx.Err() != nil:
		w.result.Outcome = domain.Refused(connector.RefusedDisconnected)
	case w.service.deps.Desktop.Facts().Closed:
		w.result.Outcome = domain.Refused(connector.RefusedAuthority)
	default:
		return true
	}
	switch step {
	case domain.StepConnecting:
		w.result.Step = domain.StepConnectAdmission
	case domain.StepKeySaved:
		w.result.Step = domain.StepKeyAdmission
	}
	return false
}

func (w *workflow) admit() func() {
	admission := domain.StepKeyAdmission
	if w.command.Key == nil {
		admission = domain.StepSavedConnection
	}
	if !w.enter(admission) {
		return nil
	}
	if w.command.AfterStops != nil && *w.command.AfterStops != w.owner.ownerStops {
		w.result.Outcome = domain.Refused(connector.RefusedDisconnected)
		return nil
	}
	w.service.overtake()
	release, denied := w.service.deps.Reservation.ReserveKeyChange(w.ctx)
	if release == nil {
		w.result.Outcome = domain.Outcome{Status: denied.Status, Code: denied.Code}
		return nil
	}
	return release
}

func (w *workflow) binding() connector.KeyBinding {
	return connector.KeyBinding{Revision: w.revision, ComputerID: w.command.ComputerID}
}

func (w *workflow) loadSettings() bool {
	origin := w.service.deps.Records.Current(w.ctx)
	held, denial := domain.Admit(origin, w.binding(), w.command.TunnelID, w.command.Key, w.command.Recovery)
	if denial != "" {
		w.result.Outcome = domain.Refused(denial)
		if denial == connector.RefusedUnknown {
			w.result.Status = Unknown
		}
		return false
	}
	w.held = held
	return true
}

func (w *workflow) current() bool {
	origin := w.service.deps.Records.Current(w.ctx)
	next, ok := domain.Follow(origin, w.binding(), w.held.Computer.Generation)
	if !ok {
		w.result.Outcome = domain.Outcome{Status: Refused, Code: changed}
		return false
	}
	w.held = next
	return true
}

func (w *workflow) discover() bool {
	if w.held.Connector.TunnelClient != nil || w.command.Recovery != nil {
		return true
	}
	if !w.enter(domain.StepDiscovery) {
		return false
	}
	published := w.service.discover(w.ctx, w.held, w.command.Fixture)
	w.result.Outcome = domain.Outcome{Status: published.Status, Code: published.Code}
	if w.result.Status != Done || w.result.Code != "" {
		return false
	}
	if published.Document == nil {
		w.result.Outcome = domain.Outcome{Status: Unknown, Code: domain.CodeStep}
		return false
	}
	w.revision = published.Document.Count("revision")
	if !w.current() {
		return false
	}
	if w.held.Connector.TunnelClient == nil {
		w.result.Outcome = domain.Outcome{Status: Unknown, Code: domain.CodeStep}
		return false
	}
	return true
}

func (w *workflow) stopForReplacement() bool {
	if w.command.Key == nil || w.held.Connector.Runtime == nil {
		return true
	}
	if !w.current() || !w.enter(domain.StepStopping) {
		return false
	}
	halted := w.service.stop(w.ctx, StopCommand{By: domain.Owner}, w.owner, &w.revision)
	if halted.Status != Done || halted.Code != "" {
		w.result.Outcome = halted.Outcome
		w.result.StopSettles = halted.Status == Unknown &&
			(halted.Code == string(connector.RefusedStopUnconfirmed) || halted.Code == client.TunnelEarlierClient)
		return false
	}
	if halted.revision == 0 {
		w.result.Outcome = domain.Outcome{Status: Unknown, Code: domain.CodeStep}
		return false
	}
	w.revision = halted.revision
	if !w.current() {
		return false
	}
	if w.held.Connector.Runtime != nil {
		w.result.Outcome = domain.Outcome{Status: Unknown, Code: domain.CodeStep}
		return false
	}
	return true
}

func (w *workflow) saveKey() bool {
	if w.command.Key == nil {
		return true
	}
	if !w.current() || !w.enter(domain.StepKeySaved) {
		return false
	}
	change := capability.KeyChange{
		Binding:  w.binding(),
		TunnelID: w.command.TunnelID,
		Key:      w.command.Key,
		Recovery: w.command.Recovery,
	}
	saved := w.service.deps.Keys.Configure(context.WithoutCancel(w.ctx), change)
	w.result.Outcome, w.result.Recovery = domain.Outcome{Status: saved.Status, Code: saved.Code}, saved.Recovery
	if saved.Status != Done || saved.Code != "" {
		return false
	}
	w.revision = saved.Revision
	w.result.Step = domain.StepConnectAdmission
	if !w.current() {
		return false
	}
	if !domain.KeySaved(w.held, w.command.TunnelID) {
		w.result.Outcome, w.result.Step = domain.Outcome{Status: Unknown, Code: domain.CodeStep}, domain.StepKeySaved
		return false
	}
	return true
}

func (w *workflow) start() bool {
	c := domain.Connection{Saved: w.held, Process: w.service.deps.Starts.State()}
	plan := c.PlanStart(w.service.deps.BuildID, w.command.Key != nil)
	switch plan {
	case domain.Unresolved:
		w.result.Outcome = domain.Outcome{Status: Unknown, Code: string(connector.RefusedUnknown)}
		return false
	case domain.CheckRunning:
		return true
	}
	step := domain.StepConnecting
	if w.command.Key == nil {
		step = domain.StepSavedConnection
		if plan == domain.Repair {
			step = domain.StepRepair
		}
	}
	if !w.current() || !w.enter(step) {
		return false
	}
	answer := w.service.run(w.owner, w.held.Connector.Runtime != nil, true)
	w.result.Outcome = answered(answer)
	return w.result.Status == Done && w.result.Code == ""
}

func (w *workflow) checkHealth() {
	check := domain.StepHealth
	if w.command.Key == nil {
		check = domain.StepSavedHealth
	}
	if !w.enter(check) {
		return
	}
	evidence := w.result.Evidence
	w.result.Attempt = nil
	w.result.Evidence = nil
	shown, read := w.service.saved(w.ctx)
	c := domain.Connection{Saved: shown, Process: w.service.deps.Starts.State()}
	if !read || !c.CanSample(w.service.deps.BuildID, evidence) {
		w.result.Outcome = domain.Refused(connector.RefusedAppChanged)
		return
	}
	polling, code := w.service.health(w.ctx, c.Process)
	if code != "" {
		w.result.Outcome = domain.Outcome{Status: Refused, Code: code}
		return
	}
	latest, read := w.service.saved(w.ctx)
	if w.ctx.Err() != nil || !read || latest.Revision != shown.Revision ||
		!c.Accepts(w.service.deps.Starts.State(), polling) {
		w.result.Outcome = domain.Refused(connector.RefusedAppChanged)
		return
	}
	polling.ComputerGeneration = shown.Computer.Generation
	w.result.Step, w.result.Polling, w.result.Outcome = domain.StepConnected, polling, domain.Outcome{Status: Done}
}
