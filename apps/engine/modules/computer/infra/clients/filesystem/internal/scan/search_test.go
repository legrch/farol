package scan

import (
	"context"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// TestSearchPure* never opens a workspace, touches native storage or spawns a
// helper. TestSearchNative* uses disposable real filesystem state and MUST be
// selected separately once the exclusive native lane has been released.
func pureSearch(t *testing.T, pattern string) *Search {
	t.Helper()
	expression, err := SearchExpression(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return &Search{
		Ctx:        context.Background(),
		Deadline:   time.Now().Add(time.Minute),
		Expression: expression,
		Result:     &clientport.SearchResult{Matches: []workspace.Match{}},
	}
}

func TestSearchPureSaysThatItStoppedEarly(t *testing.T) {
	late := pureSearch(t, "hit")
	late.Deadline = time.Now().Add(-time.Second)
	if err := late.checkpoint(); err != nil || !late.stop || !late.Result.Unshown.StoppedEarly || !late.Result.ScanLimited {
		t.Fatalf("deadline: %+v %v", late.Result, err)
	}
	full := pureSearch(t, "hit")
	full.bytes = searchTotalBytes - 1
	if allowed, err := full.allowBytes(2, searchFileBytes, false); err != nil || allowed || !full.stop || !full.Result.Unshown.StoppedEarly || !full.Result.ScanLimited {
		t.Fatalf("byte budget: %+v %v", full.Result, err)
	}
	// A single file over its own bound stops nothing.
	large := pureSearch(t, "hit")
	if allowed, err := large.allowBytes(searchFileBytes+1, searchFileBytes, false); err != nil || allowed || large.stop || large.Result.Unshown.StoppedEarly {
		t.Fatalf("one large file: %+v %v", large.Result, err)
	}
}
