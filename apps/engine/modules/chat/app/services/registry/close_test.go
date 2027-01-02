package registry

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestCloseGivesTheOwnershipUpOnceAndEndsTheService(t *testing.T) {
	w := opened(t)
	id := w.admit()
	for range 2 {
		if err := w.s.Close(background, CloseCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	if w.disk.owned || w.disk.closes != 1 {
		t.Fatal(w.disk.owned, w.disk.closes)
	}
	for name, call := range map[string]func() error{
		"open":  func() error { _, err := w.s.Open(background, OpenCommand{}); return err },
		"read":  func() error { _, err := w.s.Read(background, ReadQuery{}); return err },
		"admit": func() error { _, err := w.s.Admit(background, AdmitCommand{}); return err },
		"remove": func() error {
			_, err := w.s.Remove(background, RemoveCommand{
				ID:     id,
				TurnID: w.turnOf(id),
			})
			return err
		},
		"drain": func() error { _, err := w.s.Drain(background, DrainCommand{}); return err },
	} {
		if err := call(); !errors.Is(err, ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if len(w.disk.held().Tasks) != 1 || w.disk.owned {
		t.Fatal("close changed the tasks or took them again")
	}
}

func TestCloseBeforeOpenTouchesNothing(t *testing.T) {
	w := fresh(t)
	if err := w.s.Close(background, CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	_, err := w.s.Open(background, OpenCommand{})
	refused(t, err, ErrUnavailable)
	if w.disk.owned || w.disk.loads != 0 {
		t.Fatal("taken after close")
	}
}

func TestCloseAnswersAFailedRelease(t *testing.T) {
	w := opened(t)
	w.disk.released = errors.New("disk")
	err := w.s.Close(background, CloseCommand{})
	refused(t, err, w.disk.released)
	if err := w.s.Close(background, CloseCommand{}); err != nil {
		t.Fatal(err)
	}
}

// The ownership outlives the running save: another owner that got the file
// during it could be written over.
func TestCloseWaitsForTheRunningSave(t *testing.T) {
	w := opened(t)
	saving, finish := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	t.Cleanup(release)
	w.disk.during = func() {
		close(saving)
		<-finish
	}
	admitted := make(chan error, 1)
	go func() {
		_, err := w.s.Admit(background, AdmitCommand{})
		admitted <- err
	}()
	<-saving
	closed := make(chan error, 1)
	go func() {
		err := w.s.Close(background, CloseCommand{})
		closed <- err
	}()
	select {
	case <-closed:
		t.Fatal("given up during a save")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-admitted; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if len(w.disk.held().Tasks) != 1 || w.disk.owned || !slices.Equal(w.log.all, nil) {
		t.Fatal(w.disk.held(), w.disk.owned, w.log.all)
	}
}
