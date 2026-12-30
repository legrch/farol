package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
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
		client.ObservationWorkspace
	}
)

func (c *Contract) Observer(current reading, workspace physical) (*Observer, error) {
	if c == nil || c.service == nil {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	return boundObserver(processsvc.NewObserver(c.service, current, workspace))
}

func boundObserver(out processReader, err error) (*Observer, error) {
	if err != nil {
		return nil, failure(err)
	}
	if out == nil || out == (*processsvc.Observer)(nil) {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	return &Observer{observer: out}, nil
}

// ConnectorObserver is a trusted constructor selection on the SAME retained
// Contract. Current correlation is separate from the handle and output window
// request DTO; it cannot retrofit original provenance or renew execution.
func (c *Contract) ConnectorObserver(current connected, workspace physical) (*Observer, error) {
	if c == nil || c.service == nil {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	return boundObserver(processsvc.NewConnectorObserver(c.service, current, workspace))
}

func (o *Observer) Read(ctx context.Context, request ReadRequest) (*ReadResponse, error) {
	if o == nil || o.observer == nil {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	out, err := o.observer.Read(ctx, processsvc.OutputCommand{Tail: request.Tail, Handle: request.Handle, StdoutOffset: request.StdoutOffset, StderrOffset: request.StderrOffset})
	return readResponse(out, err)
}
