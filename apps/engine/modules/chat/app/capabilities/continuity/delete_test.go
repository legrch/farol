package continuity

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestDelete(t *testing.T) {
	store := newMemory()
	store.sessions[binding] = session.New(binding)
	f, deleted := &fences{}, []string{}
	tasks := stored{deleted: &deleted}
	c := launch(Deps{
		Store:  store,
		Tasks:  tasks,
		Fences: f,
	})
	c.follow = true // as after a recovery
	checkDelete(t, c, store, f, tasks, &deleted)
}

func checkDelete(t *testing.T, c *Capability, store *memory, f *fences, tasks stored, deleted *[]string) {
	t.Helper()
	// A removal cut off before it begins removes nothing.
	ended, end := context.WithCancel(context.Background())
	c.deps.Store = ending{store, end}
	if err := c.Delete(ended, "cut"); err != context.Canceled || len(*deleted) != 0 {
		t.Fatal(err, *deleted)
	}
	c.deps.Store = store
	if err := c.Delete(context.Background(), "closed"); err != nil ||
		!slices.Equal(*deleted, []string{"closed"}) || !slices.Equal(f.released, []string{"closed"}) {
		t.Fatal(err, *deleted, f.released)
	}
	f.released, tasks.deleteErr = nil, failed
	c.deps.Tasks = tasks
	if err := c.Delete(context.Background(), "held"); err == nil || len(f.released) != 0 {
		t.Fatal("a refused delete keeps the fences", err, f.released)
	}
	if err := c.Delete(context.Background(), ""); err != requestInvalid {
		t.Fatal(err)
	}
}

func TestForgetRemovesUnderTheStoredModel(t *testing.T) {
	var removed []session.Binding
	c := launch(Deps{Tasks: stored{removed: &removed}})
	if err := c.Delete(context.Background(), "task"); err != nil {
		t.Fatal(err)
	}
	c.deps.Tasks = stored{
		removed:   &removed,
		deleteErr: failed,
	}
	if err := c.Delete(context.Background(), "task"); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	want := session.StoredBinding("task")
	if !reflect.DeepEqual(removed, []session.Binding{want, want}) {
		t.Fatal(removed)
	}
}

// A removal beside a recovery that has read the context would leave the fence
// which the recovery then raises for it.
func TestARemovalWaitsForTheRecoveryUnderWay(t *testing.T) {
	reading, finish := make(chan struct{}), make(chan struct{})
	var deleted []string
	r := launch(Deps{Tasks: stored{
		deleted: &deleted,
		during:  func() { close(reading); <-finish },
	},
		Fences: &fences{standing: true}})
	ran := make(chan error, 1)
	go func() {
		_, err := r.Recover(context.Background(), capabilityport.RecoverContextParams{
			Tasks:  nil,
			Loaded: false,
		})
		ran <- err
	}()
	<-reading
	ended, end := context.WithCancel(context.Background())
	end()
	if err := r.Delete(ended, "task"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(finish)
	if err := <-ran; err != nil || len(deleted) != 0 {
		t.Fatal(err, deleted)
	}
	if err := r.Delete(context.Background(), "task"); err != nil || len(deleted) != 1 {
		t.Fatal(err, deleted)
	}
}
