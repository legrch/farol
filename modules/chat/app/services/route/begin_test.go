package route

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

func TestBeginNumbersTheTurnAndNamesItsAdmission(t *testing.T) {
	w := newWorld(t)
	got := w.admitted("t", "a")
	begun, err := w.service.Begin(ctx, BeginCommand{got.Turn})
	if err != nil || *begun != (BeginResult{Epoch: 1, Admission: "task-t"}) {
		t.Fatal(begun, err)
	}
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1"}) {
		t.Fatal(w.tasks.seen())
	}
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.TurnState) || len(w.tasks.seen()) != 1 {
		t.Fatal("begun twice", err)
	}
}

// A refusal of the registry and an unproven begin both refuse the turn and
// release its record, since nothing was sent. Only the unproven one asks the
// registry to settle that epoch.
func TestBeginRefusedOrUnprovenRefusesTheTurn(t *testing.T) {
	for _, test := range []struct {
		name  string
		given peer.TaskAnswer
		code  turn.Code
		calls []string
		task  string
		log   string
	}{
		{"refused", peer.TaskAnswer{Outcome: peer.TaskRefused, Code: "TASK_CAPACITY_REACHED"}, "TASK_CAPACITY_REACHED",
			[]string{"begin t 1"}, "", ""},
		{"refused without a word", peer.TaskAnswer{Outcome: peer.TaskRefused}, turn.TurnState, []string{"begin t 1"}, "", ""},
		{"unproven", peer.TaskAnswer{Outcome: peer.TaskUnreadable}, turn.StateUnknown,
			[]string{"begin t 1", "settle t 1 idle"}, "idle", "route task begin was not proven"},
		{"unproven with a word", peer.TaskAnswer{Outcome: peer.TaskUnreadable, Code: "TASK_STATE_UNAVAILABLE"},
			"TASK_STATE_UNAVAILABLE", []string{"begin t 1", "settle t 1 idle"}, "idle", "route task begin was not proven"},
		{"no answer", peer.TaskAnswer{}, turn.StateUnknown,
			[]string{"begin t 1", "settle t 1 idle"}, "idle", "route task begin was not proven"},
	} {
		w := newWorld(t)
		w.tasks.answers["begin"] = test.given
		got := w.admitted("t", "a")
		key := keyOf("t", "a")
		w.at["records.release"] = func() {
			if !w.records.has(key) {
				t.Error("released twice")
			}
		}
		// Only what may have been written is marked unproven.
		if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, test.code) ||
			errors.Is(err, ErrUnproven) != (test.log != "") {
			t.Fatal(test.name, err)
		}
		if !slices.Equal(w.tasks.seen(), test.calls) || w.tasks.wrote("t") != test.task || w.log.all() != test.log {
			t.Fatal(test.name, w.tasks.seen(), w.tasks.wrote("t"), w.log.all())
		}
		if w.records.has(key) || w.active() != 0 || w.clock.armed() != 0 || len(w.service.turns) != 0 {
			t.Fatal(test.name, "kept")
		}
		if _, err := w.service.Start(ctx, StartCommand{got.Turn}); !errors.Is(err, turn.TurnState) {
			t.Fatal(test.name, "launched without a proven begin", err)
		}
	}
}

// Without the admission's name there is nothing a settlement could reach.
func TestBeginUnprovenWithoutAnAdmissionSettlesNothing(t *testing.T) {
	w := newWorld(t)
	w.tasks.nameless, w.tasks.answers["begin"] = true, peer.TaskAnswer{Outcome: peer.TaskUnreadable}
	got := w.admitted("t", "a")
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.StateUnknown) {
		t.Fatal(err)
	}
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1"}) || w.records.has(keyOf("t", "a")) ||
		w.log.all() != "route task begin was not proven" {
		t.Fatal(w.tasks.seen(), w.log.all())
	}
}

func TestBeginOfABusyThreadReleasesTheRecord(t *testing.T) {
	w := newWorld(t)
	w.started("t", "a")
	got := w.admitted("t", "b")
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.ThreadBusy) {
		t.Fatal(err)
	}
	if w.records.has(keyOf("t", "b")) || !w.records.has(keyOf("t", "a")) || len(w.tasks.seen()) != 2 ||
		w.active() != 1 || w.clock.armed() != 1 {
		t.Fatal(w.tasks.seen(), w.active())
	}
}

// A record that was not proven removed makes any refusal of the begin unproven.
func TestARefusedBeginWhoseRecordMayStayIsUnproven(t *testing.T) {
	for _, release := range []repo.TurnRelease{repo.ReleaseUnknown, repo.ReleaseUnavailable} {
		w := newWorld(t)
		w.tasks.answers["begin"] = peer.TaskAnswer{Outcome: peer.TaskRefused}
		got := w.admitted("t", "a")
		w.records.release = release
		if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.TurnState) || !errors.Is(err, ErrUnproven) {
			t.Fatal(release, err)
		}
		w = newWorld(t)
		w.started("t", "a")
		busy := w.admitted("t", "b")
		w.records.release = release
		if _, err := w.service.Begin(ctx, BeginCommand{busy.Turn}); !errors.Is(err, turn.ThreadBusy) || !errors.Is(err, ErrUnproven) {
			t.Fatal(release, "busy", err)
		}
	}
}

// late is a world whose first Begin was not proven and whose admission is still
// out.
func late(t *testing.T) (*world, chan string) {
	t.Helper()
	w := newWorld(t)
	w.strict = false
	out := make(chan string, 1)
	w.tasks.nameless, w.tasks.late = true, out
	w.tasks.answers["begin"] = peer.TaskAnswer{Outcome: peer.TaskUnreadable}
	got := w.admitted("t", "a")
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.StateUnknown) || !errors.Is(err, ErrUnproven) {
		t.Fatal(err)
	}
	w.tasks.mu.Lock()
	w.tasks.nameless, w.tasks.late = false, nil
	delete(w.tasks.answers, "begin")
	w.tasks.mu.Unlock()
	return w, out
}

// An admission that comes after its answer is left idle before the thread's next
// turn; until then the thread takes none, and other threads are not held back.
func TestBeginSettlesAnAdmissionThatComesLate(t *testing.T) {
	w, out := late(t)
	busy := w.admitted("t", "b")
	if _, err := w.service.Begin(ctx, BeginCommand{busy.Turn}); !errors.Is(err, turn.ThreadBusy) || errors.Is(err, ErrUnproven) {
		t.Fatal(err)
	}
	if w.records.has(keyOf("t", "b")) || !slices.Equal(w.tasks.seen(), []string{"begin t 1"}) {
		t.Fatal(w.tasks.seen())
	}
	w.begun("u", "a")
	out <- "task-t"
	w.eventually("the compensation", func() bool { return w.host.changed() == 1 })
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1", "begin u 1", "settle t 1 idle"}) || w.tasks.wrote("t") != "idle" {
		t.Fatal(w.tasks.seen(), w.tasks.wrote("t"))
	}
	w.begun("t", "c")
	if len(w.tasks.faults) != 0 {
		t.Fatal(w.tasks.faults)
	}
	w.close()
}

// Close waits for an admission that is still out, and one that made none is
// neither settled nor announced.
func TestCloseWaitsForALateAdmission(t *testing.T) {
	w, out := late(t)
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if result, err := w.service.Close(short, CloseCommand{}); err != nil || result.Confirmed {
		t.Fatal(result, err)
	}
	out <- ""
	w.close()
	if !slices.Equal(w.tasks.seen(), []string{"begin t 1"}) || w.host.changed() != 0 || len(w.service.unsettled) != 0 {
		t.Fatal(w.tasks.seen(), w.host.changed())
	}
}

// A Begin that was in the registry when the Service closed still has its late
// admission awaited, by the next Close.
func TestTheNextCloseWaitsForWhatACallInFlightStarted(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	out := make(chan string, 1)
	w.tasks.nameless, w.tasks.late = true, out
	w.tasks.answers["begin"] = peer.TaskAnswer{Outcome: peer.TaskUnreadable}
	got := w.admitted("t", "a")
	arrived, release := make(chan struct{}), make(chan struct{})
	w.at["tasks.begin"] = func() {
		close(arrived)
		<-release
	}
	begun := make(chan error, 1)
	go func() {
		_, err := w.service.Begin(ctx, BeginCommand{got.Turn})
		begun <- err
	}()
	<-arrived
	w.close()
	close(release)
	if err := <-begun; !errors.Is(err, ErrUnproven) {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if result, err := w.service.Close(short, CloseCommand{}); err != nil || result.Confirmed {
		t.Fatal(result, err)
	}
	out <- "task-t"
	w.close()
	if w.tasks.wrote("t") != "idle" {
		t.Fatal(w.tasks.seen(), w.tasks.wrote("t"))
	}
}
