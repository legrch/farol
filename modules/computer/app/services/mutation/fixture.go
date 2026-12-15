package mutation

// Fixture is a test seam: it builds an Attempt in a given state, so
// composition tests can stage ledger records without the engine. Production
// never constructs it.
type Fixture struct {
	Workspace, Path string
	Generation      uint64
	Service         *ConnectorService
}

// Attempt is a new attempt in the fixture's state.
func (f Fixture) Attempt() *Attempt {
	return &Attempt{workspace: f.Workspace, path: f.Path, generation: f.Generation, service: f.Service}
}
