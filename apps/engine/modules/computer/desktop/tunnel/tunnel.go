// Package tunnel is the desktop adapter of the connector's tunnel client: the
// computer.tunnel.* methods over its owner in app/services/tunnel. The desktop
// reads the client and probes a file. It configures, starts and stops none.
//
// A refused answer says that the call changed nothing. An unknown one says that
// it may have.
package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Owner is the owner of the tunnel as the desktop reaches it.
type Owner interface {
	Probe(context.Context, service.ProbeCommand) (*service.ProbeResult, error)
	Observe(context.Context, service.ObserveQuery) (*service.ObserveResult, error)
	Check(context.Context, service.CheckQuery) (*service.CheckResult, error)
}

var _ Owner = (*service.Service)(nil)

// Adapter is the desktop side of one backend's tunnel owner.
type Adapter struct{ Service Owner }

// Methods exposes the tunnel owner and its queue.
func (a Adapter) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"computer.tunnel.probe":   {Handle: a.probe},
		"computer.tunnel.observe": {Concurrent: true, Handle: a.observe},
	}
}

func refused(code string) (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: code}, nil
}

func (a Adapter) probe(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerTunnelProbe
	if !envelope.DecodeRead(r, "ComputerTunnelProbe", &body) {
		return envelope.InvalidRequest()
	}
	selection := client.TunnelSelection{Path: body.ExecutablePath}
	if body.ExpectedPath != nil || body.ExpectedSha256 != nil {
		selection.Expected = &client.TunnelExecutable{Path: value(body.ExpectedPath), SHA256: value(body.ExpectedSha256)}
	}
	probed, err := a.Service.Probe(ctx, service.ProbeCommand{
		Host: service.Host{Root: body.Host.Root, Home: body.Host.Home, Temp: body.Host.Temp}, Selection: selection})
	switch {
	case err != nil:
		return nil, err
	case probed.Refused != "":
		return refused(probed.Refused)
	}
	return envelope.ShapedResult("ComputerTunnelJob", wire.ComputerTunnelJob{Job: decimal(probed.Job)}, nil)
}

// observe answers the state, with what the caller asked for: the next item of
// the queue, or one read of the running tunnel. Asked whether a runtime is ready
// it is the owner's health check, which is judged.
func (a Adapter) observe(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ComputerTunnelObserve
	if !envelope.DecodeRead(r, "ComputerTunnelObserve", &body) {
		return envelope.InvalidRequest()
	}
	if body.Ready != nil {
		return a.check(ctx, *body.Ready)
	}
	seen, err := a.Service.Observe(ctx, service.ObserveQuery{Next: asked(body.Next), Health: asked(body.Health), Polling: asked(body.Polling)})
	if err != nil {
		return nil, err
	}
	return envelope.ShapedResult("ComputerTunnelObservation", wire.ComputerTunnelObservation{State: state(seen.State),
		Health: health(seen.Health), Polling: polling(seen.Polling), Done: done(seen.Done), Report: report(seen.Report)}, nil)
}

// check answers a refusal by what it is worth: unavailable is what the sample
// found, refused says nothing about the runtime.
func (a Adapter) check(ctx context.Context, runtime string) (*envelope.Outcome, error) {
	checked, err := a.Service.Check(ctx, service.CheckQuery{Runtime: runtime})
	switch {
	case err != nil:
		return nil, err
	case checked.Refused != "" && checked.Evidence:
		return &envelope.Outcome{Status: "unavailable", Code: checked.Refused}, nil
	case checked.Refused != "":
		return refused(checked.Refused)
	}
	return envelope.ShapedResult("ComputerTunnelObservation", wire.ComputerTunnelObservation{State: state(checked.State),
		Ready: &checked.Ready, Verdict: text(string(checked.Verdict)), Polling: polling(checked.Polling)}, nil)
}

func state(seen service.Snapshot) wire.ComputerTunnelState {
	shown := wire.ComputerTunnelState{Running: seen.Running, Unresolved: seen.Unresolved, RuntimeGeneration: text(seen.RuntimeGeneration),
		Stops: decimal(seen.Stops), Revision: decimal(seen.Revision)}
	if exit := seen.Exit; exit != nil {
		shown.Exit = &wire.ComputerTunnelExit{Exited: exit.Exited, Code: status(exit.Code), Signal: text(exit.Signal)}
	}
	return shown
}

func done(end *service.Done) *wire.ComputerTunnelDone {
	if end == nil {
		return nil
	}
	return &wire.ComputerTunnelDone{Job: decimal(end.Job), Status: string(end.End), Code: text(end.Code),
		CanonicalPath: text(end.Probed.Executable.Path), Sha256: text(end.Probed.Executable.SHA256), Version: text(end.Probed.Version)}
}

func report(told *client.TunnelReport) *wire.ComputerTunnelReport {
	if told == nil {
		return nil
	}
	state := "observed"
	if told.Unknown {
		state = "outcome_unknown"
	}
	return &wire.ComputerTunnelReport{Source: told.Source, Event: told.Event, Code: told.Code, State: state, Phase: told.Phase,
		RuntimeGeneration: told.RuntimeGeneration, ExitCode: status(told.ExitCode), Signal: text(told.Signal), Forced: told.Forced}
}

func asked(optional *bool) bool { return optional != nil && *optional }

// text is an optional field: empty is left out.
func text(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func value(optional *string) string {
	if optional == nil {
		return ""
	}
	return *optional
}

// status is an exit code, left out when there is none or it cannot be one.
func status(code *int) *int32 {
	if code == nil || int(int32(*code)) != *code {
		return nil
	}
	result := int32(*code)
	return &result
}
