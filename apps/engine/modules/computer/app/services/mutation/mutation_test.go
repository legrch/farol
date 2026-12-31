package mutation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestFixtureBuildsTheAttempt(t *testing.T) {
	engine := &struct{ capability.MutationAttempt }{}
	a := Fixture{Workspace: "work", Path: "note.md", Generation: 7, Engine: engine}.Attempt()
	if a.Workspace() != "work" || a.Path() != "note.md" || a.Generation() != 7 || a.Engine() != engine || (*Attempt)(nil).Engine() != nil {
		t.Fatal("fixture attempt differs")
	}
}

// Fixture supplies ledger records without running the engine.
type Fixture struct {
	Workspace, Path string
	Generation      uint64
	Engine          capability.MutationAttempt
}

// Attempt is a new attempt in the fixture's state.
func (f Fixture) Attempt() *Attempt {
	return &Attempt{workspace: f.Workspace, path: f.Path, generation: f.Generation, engine: f.Engine}
}
