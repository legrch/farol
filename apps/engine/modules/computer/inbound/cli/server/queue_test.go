package server

import (
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type writes func([]byte) (int, error)

func (w writes) Write(data []byte) (int, error) { return w(data) }

// losses notes each line that the stream did not take, once for each time told.
type losses struct {
	mu    sync.Mutex
	lines []string
}

func (l *losses) of(line string) func() {
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.lines = append(l.lines, line)
	}
}

func (l *losses) are(t *testing.T, want ...string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	got := slices.Clone(l.lines)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("lost %q, want %q", got, want)
	}
}

// held is a writer that takes nothing until it is let go, and says when it was
// first asked.
func held(out io.Writer) (w writes, entered, release chan struct{}) {
	entered, release = make(chan struct{}, 1), make(chan struct{})
	return func(data []byte) (int, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return out.Write(data)
	}, entered, release
}

func untold(t *testing.T) func() { return func() { t.Error("not expected") } }

func TestASlowReaderHoldsNobodyUpAndLosesNothing(t *testing.T) {
	var out strings.Builder
	w, entered, release := held(&out)
	q := newQueue(w, untold(t), untold(t))
	lost := &losses{}
	var wanted strings.Builder
	q.put([]byte("first"), lost.of("first"))
	<-entered
	for i := range 1000 {
		q.put([]byte(strconv.Itoa(i)), lost.of(strconv.Itoa(i)))
		wanted.WriteString(strconv.Itoa(i) + "\n")
	}
	q.close()
	q.put([]byte("late"), lost.of("late"))
	close(release)
	q.flush(time.Minute)
	if out.String() != "first\n"+wanted.String() {
		t.Fatal(out.Len())
	}
	lost.are(t, "late")
}

func TestABrokenStreamIsToldOnceAndEndsTheWriter(t *testing.T) {
	broken, calls := make(chan struct{}, 2), 0
	entered, release := make(chan struct{}), make(chan struct{})
	q := newQueue(writes(func([]byte) (int, error) {
		calls++
		close(entered)
		<-release
		return 0, io.ErrClosedPipe
	}), func() { broken <- struct{}{} }, untold(t))
	lost := &losses{}
	q.put([]byte("a"), lost.of("a"))
	<-entered
	q.put([]byte("b"), lost.of("b"))
	q.put([]byte("none"), nil)
	close(release)
	<-broken
	<-q.done
	q.put([]byte("c"), lost.of("c"))
	q.flush(time.Minute)
	if calls != 1 || len(broken) != 0 || len(q.lines) != 0 {
		t.Fatal(calls, len(broken), len(q.lines))
	}
	lost.are(t, "a", "b", "c")
}

// A write that fails as the flush gives up leaves the telling to the writer. The
// flush waits for it: the leave that follows says what is unresolved.
func TestAFlushReturnsAfterEveryLossWasTold(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	telling, told := make(chan struct{}), make(chan struct{})
	q := newQueue(writes(func([]byte) (int, error) {
		close(entered)
		<-release
		return 0, io.ErrClosedPipe
	}), func() {}, untold(t))
	lost := &losses{}
	q.put([]byte("a"), func() {
		close(telling)
		<-told
		lost.of("a")()
	})
	<-entered
	q.put([]byte("b"), lost.of("b"))
	close(release)
	<-telling
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		q.flush(time.Nanosecond)
	}()
	select {
	case <-flushed:
		t.Error("the flush returned before the losses were told")
	case <-time.After(50 * time.Millisecond):
	}
	close(told)
	<-flushed
	lost.are(t, "a", "b")
}

func TestWhatTheFlushGivesUpOnIsLost(t *testing.T) {
	var out strings.Builder
	w, entered, release := held(&out)
	q := newQueue(w, untold(t), untold(t))
	lost := &losses{}
	q.put([]byte("a"), lost.of("a"))
	<-entered
	q.put([]byte("b"), lost.of("b"))
	q.flush(time.Millisecond)
	lost.are(t, "a", "b")
	q.flush(time.Millisecond)
	// What was being written may still get out; nothing behind it does.
	close(release)
	<-q.done
	lost.are(t, "a", "b")
	if out.String() != "a\n" {
		t.Error(out.String())
	}
}

// The bound counts the line that is being written.
func TestAQueueThatIsFullTakesNoMore(t *testing.T) {
	var out strings.Builder
	w, entered, release := held(&out)
	full := 0
	q := newQueue(w, untold(t), func() { full++ })
	lost := &losses{}
	part := make([]byte, maximumQueued/4)
	for i := range 4 {
		q.put(part, lost.of("kept "+strconv.Itoa(i)))
		if i == 0 {
			<-entered
		}
	}
	lost.are(t)
	q.put([]byte("x"), lost.of("over"))
	q.put([]byte("y"), lost.of("after"))
	lost.are(t, "after", "over")
	if full != 1 {
		t.Error("told", full)
	}
	close(release)
	q.flush(time.Minute)
	if out.Len() != 4*(len(part)+1) {
		t.Error(out.Len())
	}
	lost.are(t, "after", "over")
}
