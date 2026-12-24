package mutation

import "testing"

func TestFixtureBuildsTheAttempt(t *testing.T) {
	service := &ConnectorService{}
	a := Fixture{Workspace: "work", Path: "note.md", Generation: 7, Service: service}.Attempt()
	if a.Workspace() != "work" || a.Path() != "note.md" || a.Generation() != 7 || a.Service() != service || (*Attempt)(nil).Service() != nil {
		t.Fatal("fixture attempt differs")
	}
}
