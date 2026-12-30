package continuity

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestDelete(t *testing.T) {
	store := newMemory()
	store.sessions[binding] = session.New(binding)
	f, deleted := &fences{}, []string{}
	tasks := stored{deleted: &deleted}
	c, err := NewContinuity(ContinuityDependencies{Owner: "owner", Profile: "profile", Store: store, Tasks: tasks, Fences: f, Engine: newEngine(), Gate: &sync.Mutex{}})
	if err != nil {
		t.Fatal(err)
	}
	checkDelete(t, c, store, f, tasks, &deleted)
}

func checkDelete(t *testing.T, c *Continuity, store *memory, f *fences, tasks stored, deleted *[]string) {
	t.Helper()
	// A removal cut off before it begins removes nothing.
	ended, end := context.WithCancel(context.Background())
	c.deps.Store = ending{store, end}
	if _, err := c.Delete(ended, DeleteCommand{TaskID: "cut", ModelID: "farol/chatgpt"}); err != context.Canceled || len(*deleted) != 0 {
		t.Fatal(err, *deleted)
	}
	c.deps.Store = store
	if _, err := c.Delete(context.Background(), DeleteCommand{TaskID: "closed", ModelID: "farol/chatgpt"}); err != nil ||
		!slices.Equal(*deleted, []string{"closed"}) || !slices.Equal(f.released, []string{"closed"}) {
		t.Fatal(err, *deleted, f.released)
	}
	f.released, tasks.deleteErr = nil, failed
	c.deps.Tasks = tasks
	if _, err := c.Delete(context.Background(), DeleteCommand{TaskID: "held"}); err == nil || len(f.released) != 0 {
		t.Fatal("a refused delete keeps the fences", err, f.released)
	}
	if _, err := c.Delete(context.Background(), DeleteCommand{}); err != requestInvalid {
		t.Fatal(err)
	}
}
