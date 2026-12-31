package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

var _ capability.ProcessReader = (*guard)(nil)

// observed maps one engine read to its answer. Facts that do not
// allow the state they are answered with are an unknown outcome.
func observed(out *processdomain.Reading, err error) (*ReadResult, error) {
	if err != nil {
		return nil, processdomain.Refused(err)
	}
	if out == nil {
		return nil, &processdomain.Failure{Code: "PROCESS_OBSERVATION_UNKNOWN", Unknown: true}
	}
	if !out.Observation.Consistent(out.State) {
		return nil, uncertain()
	}
	return &ReadResult{Reading: out}, nil
}
