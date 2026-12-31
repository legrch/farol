package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

const (
	discovery       Step = "discovery"
	stopping        Step = "stop"
	savedConnection Step = "saved-connection"
	repair          Step = "repair"
	savedHealth     Step = "saved-health"
	savedComplete   Step = "saved-complete"
	health          Step = "health"
	changed              = domain.BindingChanged
)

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
	case w.service.deps.Desktop.Facts().Closed:
		w.result.Outcome = refused(connector.RefusedAuthority)
	default:
		return true
	}
	switch step {
	case connecting:
		w.result.Step = connectAdmission
	case keySaved:
		w.result.Step = keyAdmission
	}
	return false
}

func (w *workflow) admit() func() {
	admission := keyAdmission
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

func (w *workflow) binding() connector.KeyBinding {
	return connector.KeyBinding{Revision: w.revision, ComputerID: w.command.ComputerID}
}

func (w *workflow) loadSettings() bool {
	origin := w.service.deps.Records.Current(w.ctx)
	held, denial := domain.Admit(origin, w.binding(), w.command.TunnelID, w.command.Key, w.command.Recovery)
	if denial != "" {
		w.result.Outcome = refused(denial)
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
	if !w.current() || !w.enter(keySaved) {
		return false
	}
	change := capability.KeyChange{
		Binding:  w.binding(),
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
	if !domain.KeySaved(w.held, w.command.TunnelID) {
		w.result.Outcome, w.result.Step = Outcome{Status: Unknown, Code: codeStep}, keySaved
		return false
	}
	return true
}

func (w *workflow) start() bool {
	c := domain.Connection{Saved: w.held, Process: w.service.deps.Starts.State()}
	plan := c.PlanStart(w.service.deps.BuildID, w.command.Key != nil)
	switch plan {
	case domain.Unresolved:
		w.result.Outcome = Outcome{Status: Unknown, Code: string(connector.RefusedUnknown)}
		return false
	case domain.CheckRunning:
		return true
	}
	step := connecting
	if w.command.Key == nil {
		step = savedConnection
		if plan == domain.Repair {
			step = repair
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
	c := domain.Connection{Saved: shown, Process: w.service.deps.Starts.State()}
	if !read || !c.CanSample(w.service.deps.BuildID, evidence) {
		w.result.Outcome = refused(connector.RefusedAppChanged)
		return
	}
	polling, code := w.service.health(w.ctx, c.Process)
	if code != "" {
		w.result.Outcome = Outcome{Status: Refused, Code: code}
		return
	}
	latest, read := w.service.saved(w.ctx)
	if w.ctx.Err() != nil || !read || latest.Revision != shown.Revision ||
		!c.Accepts(w.service.deps.Starts.State(), polling) {
		w.result.Outcome = refused(connector.RefusedAppChanged)
		return
	}
	polling.ComputerGeneration = shown.Computer.Generation
	w.result.Step, w.result.Polling, w.result.Outcome = connected, polling, Outcome{Status: Done}
}
