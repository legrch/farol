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

func (f *activeFile) ReadConfig() (repoport.ConfigFile, error) {
	if f.duringRead != nil {
		during := f.duringRead
		f.duringRead = nil
		during()
	}
	return f.fixture.ReadConfig()
}

func TestCanceledAndOverlappingRollbacksLeaveTheFileAlone(t *testing.T) {
	f := &activeFile{}
	s := New(f)
	refused := func(ctx context.Context) {
		t.Helper()
		got, err := s.RollbackModel(ctx)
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
	got, err := s.RollbackModel(t.Context())
	if err != nil || got == nil || got.Status != "done" || f.events != "read sweep backups" {
		t.Fatal(got, err, f.events)
	}
}
