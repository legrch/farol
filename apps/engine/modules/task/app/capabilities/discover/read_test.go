package discover

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// stuck holds one step of one path as a call on a dead file system does: it
// returns only once released. An empty path holds that step of every path.
type stuck struct {
	*recorded
	step string
	path string
	// skip lets that many calls of the step through first.
	skip    int32
	calls   atomic.Int32
	end     func()
	release chan struct{}
}

func hung(t *testing.T, r *recorded, step, path string, end func()) *stuck {
	h := &stuck{
		recorded: r,
		step:     step,
		path:     path,
		end:      end,
		release:  make(chan struct{}),
	}
	t.Cleanup(h.free)
	return h
}

func (h *stuck) free() {
	select {
	case <-h.release:
	default:
		close(h.release)
	}
}

// held reports a call that was held: it says nothing of the file.
func (h *stuck) held(step, path string) bool {
	select {
	case <-h.release:
		return false
	default:
	}
	if step != h.step || h.path != "" && path != h.path || h.calls.Add(1) <= h.skip {
		return false
	}
	h.end()
	<-h.release
	return true
}

func (h *stuck) Entry(name string) codex.Entry {
	if h.held("entry", name) {
		return codex.Absent
	}
	return h.recorded.Entry(name)
}

func (h *stuck) Resolve(name string) *clientport.ResolveResult {
	if h.held("resolve", name) {
		return &clientport.ResolveResult{
			Path:    "",
			Refusal: codex.Unreadable,
		}
	}
	return h.recorded.Resolve(name)
}

func (h *stuck) Versions(directory string) []string {
	if h.held("versions", directory) {
		return nil
	}
	return h.recorded.Versions(directory)
}

func (h *stuck) Identify(ctx context.Context, path string) codex.Identified {
	if h.held("identify", path) {
		return codex.Identified{Refusal: codex.Unreadable}
	}
	return h.recorded.Identify(ctx, path)
}

func (h *stuck) Inspect(ctx context.Context, path string) codex.Inspection {
	if h.held("inspect", path) {
		return codex.Inspection{}
	}
	return h.recorded.Inspect(ctx, path)
}

func searching(p codex.Places, h *stuck, c *clocks) *Capability {
	return New(Deps{
		Places:     p,
		Files:      h,
		Signatures: h,
		Deadlines:  readTimeout(c.with),
	})
}

// answered is one search, which must answer while its read still hangs.
func answered(t *testing.T, ctx context.Context, s *Capability, h *stuck) codex.Discovery {
	t.Helper()
	// The recorded readings start over with each search.
	h.read = map[string]int{}
	over := make(chan codex.Discovery, 1)
	go func() {
		result, err := s.Discover(ctx)
		if err != nil {
			t.Error(err)
		}
		over <- result
	}()
	select {
	case result := <-over:
		if result.Searched == nil {
			t.FailNow()
		}
		return result
	case <-time.After(10 * time.Second):
		t.Fatal("the search waits for a read that hangs")
		return codex.Discovery{}
	}
}

// whole is a search once the released read has returned.
func whole(t *testing.T, s *Capability, h *stuck) codex.Discovery {
	t.Helper()
	h.free()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		result := answered(t, context.Background(), s, h)
		if !result.Incomplete || time.Now().After(deadline) {
			return result
		}
	}
}

func last(c *clocks) func() { return func() { c.cancels[len(c.cancels)-1]() } }

func TestDiscoverAnswersBesideAReadThatHangs(t *testing.T) {
	all := []string{"/first offer", "/slow offer", "/last offer"}
	others := []string{"/first offer", "/last offer"}
	// The file is still judged under its other name.
	oneName := []string{chatgpt, brew, local}
	noName := []string{chatgpt, local}
	for name, held := range map[string]struct {
		step     string
		path     string
		skip     int32
		found    []string
		searched []string
	}{
		"the name":                      {"entry", app, 0, all, oneName},
		"the link":                      {"resolve", app, 0, all, oneName},
		"the link after the signature":  {"resolve", app, 1, all, oneName},
		"the bytes":                     {"identify", "/slow", 0, others, noName},
		"the signature":                 {"inspect", "/slow", 0, others, noName},
		"the bytes after the signature": {"identify", "/slow", 1, others, noName},
	} {
		t.Run(name, func(t *testing.T) {
			c := &clocks{}
			h := hung(t, slow(), held.step, held.path, last(c))
			h.skip = held.skip
			s := searching(places("", "x86"), h, c)
			// The second search begins no read of what still hangs.
			for range 2 {
				result := answered(t, context.Background(), s, h)
				if !result.Incomplete || !slices.Equal(paths(result), held.found) || !slices.Equal(result.Searched, held.searched) {
					t.Fatal(paths(result), result.Searched, result.Incomplete)
				}
				if calls := h.calls.Load(); calls != held.skip+1 {
					t.Fatal("read again while it hangs:", calls)
				}
			}
			result := whole(t, s, h)
			if result.Incomplete || !slices.Equal(paths(result), all) || len(result.Searched) != 4 {
				t.Fatal(paths(result), result.Searched, result.Incomplete)
			}
		})
	}
}

func TestDiscoverNamesNoProgramWhereEveryReadHangs(t *testing.T) {
	c := &clocks{}
	h := hung(t, slow(), "entry", "", last(c))
	s := searching(places("", "x86"), h, c)
	for range 2 {
		result := answered(t, context.Background(), s, h)
		if !result.Incomplete || len(result.Candidates) != 0 || len(result.Searched) != 0 || h.calls.Load() != 4 {
			t.Fatal(result, h.calls.Load())
		}
	}
}

func TestDiscoverAnswersBesideAListingThatHangs(t *testing.T) {
	c := &clocks{}
	h := hung(t, one(signed), "versions", "/d", last(c))
	s := searching(codex.Places{
		Fixed:    []codex.Place{{Path: brew, Source: codex.SourceHomebrew}},
		Listings: []codex.Listing{{Directory: "/d", Prefix: "v", Suffix: "codex"}},
	}, h, c)
	for range 2 {
		result := answered(t, context.Background(), s, h)
		if !result.Incomplete || !slices.Equal(paths(result), []string{"/c offer"}) ||
			!slices.Equal(result.Searched, []string{brew}) || h.calls.Load() != 1 {
			t.Fatal(result, h.calls.Load())
		}
	}
	result := whole(t, s, h)
	if result.Incomplete || !slices.Equal(result.Searched, []string{"/d", brew}) {
		t.Fatal(result)
	}
}

func TestDiscoverEndsWithItsCallerWhileAReadHangs(t *testing.T) {
	ctx, closing := context.WithCancel(context.Background())
	h := hung(t, slow(), "inspect", "/slow", closing)
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      h,
		Signatures: h,
		Deadlines:  systemclock.System{},
	})
	result := answered(t, ctx, s, h)
	// Nothing more is read for a caller that has gone.
	if !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || h.read["/last"] != 0 {
		t.Fatal(result, h.read)
	}
}

type panicking struct {
	*recorded
}

func (panicking) Resolve(string) *clientport.ResolveResult {
	panic("resolve")
}

func TestDiscoverKeepsThePanicOfAReadItWaitsFor(t *testing.T) {
	r := one(signed)
	s := New(Deps{
		Places:     places("", "x86"),
		Files:      panicking{r},
		Signatures: r,
		Deadlines:  systemclock.System{},
	})
	defer func() {
		if recover() != "resolve" {
			t.Fatal("the panic did not reach the search")
		}
	}()
	_, _ = s.Discover(context.Background())
}

type readTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f readTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (readTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
