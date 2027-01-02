package lifetime

import (
	"context"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func TestOneLifetimeAndOneScratchServeBothUsers(t *testing.T) {
	directory, lifetime := &working{}, &ending{}
	opens := 0
	shared := New(directory, profileOpens(func() (capabilityport.Profile, error) { opens++; return lifetime, nil }), systemclock.System{}, time.Now)
	var both sync.WaitGroup
	for range 8 {
		both.Add(1)
		go func() {
			defer both.Done()
			if got, err := shared.Open(); got != lifetime || err != nil {
				t.Error(got, err)
			}
		}()
	}
	both.Wait()
	// The call that happened to open the scratch may end; the directory stays.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	first, err := shared.Scratch(ended)
	second, again := shared.Scratch(context.Background())
	if opens != 1 || directory.opens != 1 || err != nil || again != nil || first != second || first.Path == "" {
		t.Fatal(opens, directory.opens, err, again)
	}
	// The calls are joined once the lifetime ended and before the scratch goes.
	join := func(context.Context) bool {
		if lifetime.closes != 1 || len(directory.closed) != 0 {
			t.Error("joined out of order", lifetime.closes, directory.closed)
		}
		return true
	}
	if err := shared.Retire(context.Background(), join); err != nil || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	if err := shared.Retire(context.Background(), returned); err != nil {
		t.Fatal("asked again", err)
	}
	if clean := (repoport.ScratchJoins{
		ClientsExited: true,
		CallsReturned: true,
	}); len(directory.closed) != 1 || directory.closed[0] != clean {
		t.Fatal("a clean end releases the scratch once", directory.closed)
	}
	if got, err := shared.Open(); got != nil || err != domain.ErrUnavailable {
		t.Fatal("reopened", got, err)
	}
	if _, err := shared.Scratch(context.Background()); err != domain.ErrUnavailable {
		t.Fatal("the scratch opened after the run", err)
	}
}
