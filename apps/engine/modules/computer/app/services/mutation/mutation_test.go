package mutation

import "testing"

func TestFixtureBuildsTheAttempt(t *testing.T) {
	service := &ConnectorService{}
	a := Fixture{Workspace: "work", Path: "note.md", Generation: 7, Service: service}.Attempt()
	if a.Workspace() != "work" || a.Path() != "note.md" || a.Generation() != 7 || a.Service() != service || (*Attempt)(nil).Service() != nil {
		t.Fatal("fixture attempt differs")
	}
}

// Fixture supplies ledger records without running the engine.
type Fixture struct {
	Workspace, Path string
	Generation      uint64
	Service         *ConnectorService
}

// Attempt is a new attempt in the fixture's state.
func (f Fixture) Attempt() *Attempt {
	return &Attempt{workspace: f.Workspace, path: f.Path, generation: f.Generation, service: f.Service}
}
