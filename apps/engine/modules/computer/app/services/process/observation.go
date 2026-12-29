package process

var _ ConnectorObservationAuthority = (*ReadLease)(nil)

// observed maps one engine read as the process contract does. Facts that do not
// allow the state they are answered with are an unknown outcome.
func observed(out *OutputResult, err error) (*ReadResult, error) {
	if err != nil {
		return nil, engine(err)
	}
	if out == nil {
		return nil, &Failure{Code: "PROCESS_OBSERVATION_UNKNOWN", Unknown: true}
	}
	if !out.Observation.Consistent(out.State) {
		return nil, uncertain()
	}
	return &ReadResult{Response: out}, nil
}
