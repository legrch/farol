package versions

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	versionssvc "github.com/legrch/farol/apps/engine/modules/release/app/services/versions"
)

type kept struct {
	calls   atomic.Int32
	failure error
}

func (k *kept) RemoveOld(context.Context) error {
	k.calls.Add(1)
	return k.failure
}

type timers struct{}

func (timers) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	timer := time.NewTimer(d)
	return timer.C, timer.Stop
}

func job(repo *kept) *Job {
	return New(versionssvc.New(versionssvc.Deps{Versions: repo}), timers{})
}

func TestRunRemovesOnceAfterTheWaitAndReturnsTheError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &kept{failure: errors.New("refused")}
		ended := make(chan error, 1)
		go func() { ended <- job(repo).Run(context.Background()) }()
		time.Sleep(wait - time.Nanosecond)
		synctest.Wait()
		if repo.calls.Load() != 0 {
			t.Fatal("removed before the wait was over")
		}
		if err := <-ended; err != repo.failure || repo.calls.Load() != 1 {
			t.Fatal(err, repo.calls.Load())
		}
	})
}

func TestRunRemovesNothingOnceItsContextEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &kept{}
		ctx, cancel := context.WithCancel(context.Background())
		ended := make(chan error, 1)
		go func() { ended <- job(repo).Run(ctx) }()
		synctest.Wait()
		start := time.Now()
		cancel()
		if err := <-ended; !errors.Is(err, context.Canceled) || time.Since(start) != 0 {
			t.Fatal(err, time.Since(start))
		}
		time.Sleep(2 * wait)
		if repo.calls.Load() != 0 {
			t.Fatal("removed after the end")
		}
	})
}

func TestStartRunsTheJobOfTheProductionLaunchAlone(t *testing.T) {
	const profile = "/Users/owner/Library/Application Support/io.github.legrch.farol"
	synctest.Test(t, func(t *testing.T) {
		repo := &kept{}
		var composed []string
		compose := func(folder string) *Job {
			composed = append(composed, folder)
			return job(repo)
		}
		if other := Start(context.Background(), "darwin", "/Users/owner", "/tmp/farol-state", compose); other != nil || composed != nil {
			t.Fatal("a job for another state directory", composed)
		}
		if other := Start(context.Background(), "linux", "/Users/owner", profile+"/farol-state", compose); other != nil || composed != nil {
			t.Fatal("a job on another system", composed)
		}
		running := Start(context.Background(), "darwin", "/Users/owner", profile+"/farol-state", compose)
		if err := running.Join(); err != nil || repo.calls.Load() != 1 || len(composed) != 1 || composed[0] != profile {
			t.Fatal(err, repo.calls.Load(), composed)
		}
	})
}
