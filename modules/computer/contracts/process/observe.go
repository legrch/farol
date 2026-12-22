package process

import (
	"context"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
)

// Observer publishes only retained reads. Trusted composition selects current
// authority separately from the unchanged body DTO, using the SAME Contract.
// It cannot Prepare, Start, Cancel, restore or look up another operation.
type processReader interface {
	Read(context.Context, processsvc.OutputCommand) (*processsvc.OutputResult, error)
}

type Observer struct{ observer processReader }

// What a bound observer is selected with: the process service's own ports,
// which this contract hands to it unchanged.
type (
	reading interface {
		processsvc.ObservationAuthority
	}
	connected interface {
		processsvc.ConnectorObservationAuthority
	}
	physical interface {
		processsvc.ObservationWorkspace
	}
)

// NewRetainedObservation maps the existing read DTO onto a read-only retained
// value. Root must already select qualified cold storage and exclude an existing
// unresolved owner; this adapter cannot prove publication or restore a Child.
func NewRetainedObservation(observer processReader) (*Observer, error) {
	if observer == nil || observer == (*processsvc.RetainedObserver)(nil) {
		return nil, failure(&processsvc.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	return &Observer{observer: observer}, nil
}

func (c *Contract) Observer(current reading, workspace physical) (*Observer, error) {
	if c == nil || c.service == nil {
		return nil, failure(&processsvc.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	out, err := c.service.Observer(context.Background(), processsvc.ObserverQuery{Current: current, Workspace: workspace})
	if err != nil {
		return nil, failure(err)
	}
	return bound(out != nil, func() *processsvc.Observer { return out.Observer })
}

// ConnectorObserver is a trusted constructor selection on the SAME retained
// Contract. Current correlation is separate from the unchanged handle/offset
// request DTO; it cannot retrofit original provenance or renew execution.
func (c *Contract) ConnectorObserver(current connected, workspace physical) (*Observer, error) {
	if c == nil || c.service == nil {
		return nil, failure(&processsvc.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	out, err := c.service.ConnectorObserver(context.Background(), processsvc.ConnectorObserverQuery{Current: current, Workspace: workspace})
	if err != nil {
		return nil, failure(err)
	}
	return bound(out != nil, func() *processsvc.Observer { return out.Observer })
}

// bound refuses an engine answer that names no observer.
func bound(answered bool, selected func() *processsvc.Observer) (*Observer, error) {
	if !answered || selected() == nil {
		return nil, failure(&processsvc.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	return &Observer{observer: selected()}, nil
}

func (o *Observer) Read(ctx context.Context, request ReadRequest) (*ReadResponse, error) {
	if o == nil || o.observer == nil {
		return nil, failure(&processsvc.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	out, err := o.observer.Read(ctx, processsvc.OutputCommand{Handle: request.Handle, StdoutOffset: request.StdoutOffset, StderrOffset: request.StderrOffset})
	return readResponse(out, err)
}
