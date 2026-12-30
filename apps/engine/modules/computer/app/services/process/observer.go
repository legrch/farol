package process

// ObserverFactory binds later reads to one original process. Only that
// process can choose its retained child.
type ObserverFactory interface {
	newObserver(ObservationAuthority, ObservationWorkspace) (*Observer, error)
	newConnectorObserver(ConnectorObservationAuthority, ObservationWorkspace) (*Observer, error)
}

// NewObserver binds the original operation to a later admitted read.
func NewObserver(factory ObserverFactory, current ObservationAuthority, workspace ObservationWorkspace) (*Observer, error) {
	if factory == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return factory.newObserver(current, workspace)
}

// NewConnectorObserver requires provenance from the original connector launch.
func NewConnectorObserver(factory ObserverFactory, current ConnectorObservationAuthority, workspace ObservationWorkspace) (*Observer, error) {
	if factory == nil {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	return factory.newConnectorObserver(current, workspace)
}
