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
	w.thread("t")
	for range 2 {
		must[*CloseResult](t)(w.s.Close(background, CloseCommand{}))
	}
	if w.disk.owned || w.disk.closes != 1 {
		t.Fatal(w.disk.owned, w.disk.closes)
	}
	for name, call := range map[string]func() error{
		"open":  func() error { _, err := w.s.Open(background, OpenCommand{}); return err },
		"read":  func() error { _, err := w.s.Read(background, ReadQuery{}); return err },
		"admit": func() error { _, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner}); return err },
		"remove": func() error {
			_, err := w.s.Remove(background, RemoveCommand{ID: "t", TurnID: w.turnOf("t")})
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
	must[*CloseResult](t)(w.s.Close(background, CloseCommand{}))
	_, err := w.s.Open(background, OpenCommand{})
	refused(t, err, ErrUnavailable)
	if w.disk.owned || w.disk.loads != 0 {
		t.Fatal("taken after close")
	}
}

func TestCloseAnswersAFailedRelease(t *testing.T) {
	w := opened(t)
	w.disk.released = errors.New("disk")
	_, err := w.s.Close(background, CloseCommand{})
	refused(t, err, w.disk.released)
	must[*CloseResult](t)(w.s.Close(background, CloseCommand{}))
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
		_, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner})
		admitted <- err
	}()
	<-saving
	closed := make(chan error, 1)
	go func() {
		_, err := w.s.Close(background, CloseCommand{})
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
