package session

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestForgetRemovesUnderTheStoredModel(t *testing.T) {
	store := &restorer{}
	r := NewRecovery(HoldFences(&fences{}), store)
	if _, err := r.Forget(context.Background(), ForgetCommand{TaskID: "task"}); err != nil {
		t.Fatal(err)
	}
	store.err = failed
	if _, err := r.Forget(context.Background(), ForgetCommand{TaskID: "task"}); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	want := DeleteCommand{TaskID: "task", ModelID: "chatgpt"}
	if !reflect.DeepEqual(store.deleted, []DeleteCommand{want, want}) {
		t.Fatal(store.deleted)
	}
}

// A removal beside a recovery that has read the context would leave the fence
// which the recovery then raises for it.
func TestARemovalWaitsForTheRecoveryUnderWay(t *testing.T) {
	reading, finish := make(chan struct{}), make(chan struct{})
	store := &restorer{during: func() { close(reading); <-finish }}
	r := NewRecovery(HoldFences(&fences{standing: true}), store)
	ran := make(chan error, 1)
	go func() {
		_, err := r.Run(context.Background(), RunCommand{})
		ran <- err
	}()
	<-reading
	ended, end := context.WithCancel(context.Background())
	end()
	if _, err := r.Forget(ended, ForgetCommand{TaskID: "task"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(finish)
	if err := <-ran; err != nil || len(store.deleted) != 0 {
		t.Fatal(err, store.deleted)
	}
	if _, err := r.Forget(context.Background(), ForgetCommand{TaskID: "task"}); err != nil || len(store.deleted) != 1 {
		t.Fatal(err, store.deleted)
	}
}
