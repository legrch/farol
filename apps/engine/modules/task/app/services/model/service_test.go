package model

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

type activeFile struct {
	fixture
	duringRead func()
}

func (f *activeFile) Read() (repoport.ConfigFile, error) {
	if f.duringRead != nil {
		during := f.duringRead
		f.duringRead = nil
		during()
	}
	return f.fixture.Read()
}

func TestCanceledAndOverlappingRollbacksLeaveTheFileAlone(t *testing.T) {
	f := &activeFile{}
	s := New(f)
	refused := func(ctx context.Context) {
		t.Helper()
		got, err := s.Rollback(ctx, RollbackCommand{})
		if err != nil || got == nil || got.Status != "refused" || f.events != "" {
			t.Fatal(got, err, f.events)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	refused(ctx)
	f.duringRead = func() {
		refused(t.Context())
	}
	got, err := s.Rollback(t.Context(), RollbackCommand{})
	if err != nil || got == nil || got.Status != "done" || f.events != "read sweep backups" {
		t.Fatal(got, err, f.events)
	}
}
