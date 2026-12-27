package server

import (
	"io"
	"strconv"
	"strings"
	"testing"
	"time"
)

type writes func([]byte) (int, error)

func (w writes) Write(data []byte) (int, error) { return w(data) }

func TestASlowReaderHoldsNobodyUpAndLosesNothing(t *testing.T) {
	entered, held := make(chan struct{}, 1), make(chan struct{})
	var out strings.Builder
	q := newQueue(writes(func(data []byte) (int, error) {
		select {
		case entered <- struct{}{}:
			<-held
		default:
		}
		return out.Write(data)
	}), func() { t.Error("not broken") })
	var wanted strings.Builder
	q.put([]byte("first"))
	<-entered
	for i := range 1000 {
		q.put([]byte(strconv.Itoa(i)))
		wanted.WriteString(strconv.Itoa(i) + "\n")
	}
	q.close()
	q.put([]byte("late"))
	q.flush(time.Millisecond) // the reader still holds the first line
	close(held)
	q.flush(time.Minute)
	if out.String() != "first\n"+wanted.String() {
		t.Fatal(out.Len())
	}
}

func TestABrokenStreamIsToldOnceAndEndsTheWriter(t *testing.T) {
	broken, calls := make(chan struct{}, 2), 0
	q := newQueue(writes(func([]byte) (int, error) { calls++; return 0, io.ErrClosedPipe }), func() { broken <- struct{}{} })
	q.put([]byte("a"))
	q.put([]byte("b"))
	<-broken
	<-q.done
	q.put([]byte("c"))
	q.flush(time.Minute)
	if calls != 1 || len(broken) != 0 || len(q.lines) != 0 {
		t.Fatal(calls, len(broken), len(q.lines))
	}
}
