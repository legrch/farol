package progress

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type lines struct {
	mu     sync.Mutex
	text   strings.Builder
	broken bool
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.broken {
		return 0, errors.New("gone")
	}
	return l.text.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// A line is written each second in which the count grew, and none while it
// stands.
func TestReportSaysOnlyThatTheReadMoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := &lines{}
		ctx := To(context.Background(), out)
		stop := Report(ctx)
		Add(ctx, 2)
		Add(ctx, 1)
		time.Sleep(every + every/2)
		if got := out.String(); got != "farol-reading 3\n" {
			t.Fatalf("%q", got)
		}
		// Nothing moves: nothing is said, however long it takes.
		time.Sleep(30 * every)
		if got := out.String(); got != "farol-reading 3\n" {
			t.Fatalf("a standing read spoke: %q", got)
		}
		Add(ctx, 4)
		time.Sleep(every)
		Add(ctx, 5)
		stop()
		stop()
		want := "farol-reading 3\nfarol-reading 7\nfarol-reading 12\n"
		if got := out.String(); got != want {
			t.Fatalf("%q", got)
		}
		Add(ctx, 1)
		time.Sleep(5 * every)
		if got := out.String(); got != want {
			t.Fatalf("a stopped report spoke: %q", got)
		}
	})
}

func TestAShortReadIsSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := &lines{}
		ctx := To(context.Background(), out)
		stop := Report(ctx)
		Add(ctx, 100)
		time.Sleep(every / 2)
		stop()
		if got := out.String(); got != "" {
			t.Fatalf("%q", got)
		}
	})
}

func TestWithoutAWriterNothingHappens(t *testing.T) {
	for _, ctx := range []context.Context{nil, context.Background(), To(context.Background(), nil)} {
		Add(ctx, 1)
		Report(ctx)()
	}
}

// The count goes on where the line cannot be delivered.
func TestAReaderThatIsGoneDoesNotStopTheRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := &lines{broken: true}
		ctx := To(context.Background(), out)
		stop := Report(ctx)
		for range 3 {
			Add(ctx, 1)
			time.Sleep(every)
		}
		stop()
	})
}
