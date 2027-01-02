package evidence

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/fake"
)

// Four folders that do not answer are the most that are held; the next is
// refused before anything is read, and a place is free again when one returns.
func TestPublishHoldsAtMostFourStalledWrites(t *testing.T) {
	o, files, timers := &owners{}, hangs(true), &fake.Timers{}
	service := New(Deps{
		Log:      o,
		Settings: o,
		Files:    files,
		Timers:   timers,
	})
	for i := range 4 {
		answer := start(service, context.Background())
		<-files.entered
		timers.Fire(i, time.Time{})
		kindOf(t, <-answer, failure.Unknown, codeUnknown)
	}
	kindOf(t, <-start(service, context.Background()), failure.Refused, codeFailed)
	if len(files.entered) != 0 || len(timers.Durations()) != 4 {
		t.Fatal("a fifth began", timers.Durations())
	}
	files.release <- struct{}{}
	<-files.returned
	for len(service.writing) == 4 {
		runtime.Gosched()
	}
	answer := start(service, context.Background())
	<-files.entered
	close(files.release)
	if got := <-answer; got.err != nil || got.result.FileName != "support.json" {
		t.Fatal(got.err)
	}
}
