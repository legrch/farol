package discover

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// stuck holds one step of one path as a call on a dead file system does: it
// returns only once released. An empty path holds that step of every path.
type stuck struct {
	*recorded
	step, path string
	// skip lets that many calls of the step through first.
	skip    int32
	calls   atomic.Int32
	end     func()
	release chan struct{}
}

func hung(t *testing.T, r *recorded, step, path string, end func()) *stuck {
	h := &stuck{recorded: r, step: step, path: path, end: end, release: make(chan struct{})}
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

func (h *stuck) Resolve(name string) (string, codex.Refusal) {
	if h.held("resolve", name) {
		return "", codex.Unreadable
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

func searching(p codex.Places, h *stuck, c *clocks) *Service {
	return New(Dependencies{Places: p, Files: h, Signatures: h, WithTimeout: c.with})
}

// answered is one search, which must answer while its read still hangs.
func answered(t *testing.T, ctx context.Context, s *Service, h *stuck) *DiscoverResult {
	t.Helper()
	// The recorded readings start over with each search.
	h.read = map[string]int{}
	over := make(chan *DiscoverResult, 1)
	go func() {
		result, err := s.Discover(ctx, DiscoverQuery{})
		if err != nil {
			t.Error(err)
		}
		over <- result
	}()
	select {
	case result := <-over:
		if result == nil {
			t.FailNow()
		}
		return result
	case <-time.After(10 * time.Second):
		t.Fatal("the search waits for a read that hangs")
		return nil
	}
}

// whole is a search once the released read has returned.
func whole(t *testing.T, s *Service, h *stuck) *DiscoverResult {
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
		step, path      string
		skip            int32
		found, searched []string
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
	s := New(Dependencies{Places: places("", "x86"), Files: h, Signatures: h, WithTimeout: context.WithTimeout})
	result := answered(t, ctx, s, h)
	// Nothing more is read for a caller that has gone.
	if !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || h.read["/last"] != 0 {
		t.Fatal(result, h.read)
	}
}

// spent ends the bound of the first look at one name once it has answered: as
// the link is resolved, or later, while the file is being read.
type spent struct {
	*recorded
	c     *clocks
	later bool
	look  context.CancelFunc
}

func (s *spent) Resolve(name string) (string, codex.Refusal) {
	canonical, refusal := s.recorded.Resolve(name)
	if name == app && s.look == nil {
		if s.look = s.c.cancels[len(s.c.cancels)-1]; !s.later {
			s.look()
		}
	}
	return canonical, refusal
}

func (s *spent) Identify(ctx context.Context, path string) codex.Identified {
	if s.later && path == "/slow" {
		s.look()
	}
	return s.recorded.Identify(ctx, path)
}

func TestDiscoverGivesALookAndItsFileATimeOfTheirOwn(t *testing.T) {
	for name, later := range map[string]bool{"as the link is resolved": false, "while the file is read": true} {
		t.Run(name, func(t *testing.T) {
			c := &clocks{}
			// Two names of "/slow", the first of them alone ahead of it.
			r := &spent{recorded: slow(), c: c, later: later}
			s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: r, WithTimeout: c.with})
			result, err := s.Discover(context.Background(), DiscoverQuery{})
			if err != nil || result.Incomplete == later ||
				!slices.Equal(paths(result), []string{"/first offer", "/slow offer", "/last offer"}) {
				t.Fatal(paths(result), result.Searched, result.Incomplete, err)
			}
			for _, bound := range c.bounds[1:] {
				if bound != candidateBudget {
					t.Fatal(c.bounds)
				}
			}
		})
	}
}

func TestDiscoverReadsNoFileOnceItsOwnTimeHasEnded(t *testing.T) {
	r, c := slow(), &clocks{}
	// The search, three bounds of the first file, the look at the next name, and
	// then the whole time ends before that file is read.
	s := New(Dependencies{Places: places("", "x86"), Files: r, Signatures: r,
		WithTimeout: func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
			if len(c.cancels) == 5 {
				c.cancels[0]()
			}
			return c.with(ctx, d)
		}})
	result, err := s.Discover(context.Background(), DiscoverQuery{})
	if err != nil || !result.Incomplete || !slices.Equal(paths(result), []string{"/first offer"}) ||
		!slices.Equal(result.Searched, []string{chatgpt}) || r.read["/slow"] != 0 || r.read["/last"] != 0 {
		t.Fatal(paths(result), result.Searched, result.Incomplete, r.read, err)
	}
}

type panicking struct{ *recorded }

func (panicking) Resolve(string) (string, codex.Refusal) { panic("resolve") }

func TestDiscoverKeepsThePanicOfAReadItWaitsFor(t *testing.T) {
	r := one(signed)
	s := New(Dependencies{Places: places("", "x86"), Files: panicking{r}, Signatures: r, WithTimeout: context.WithTimeout})
	defer func() {
		if recover() != "resolve" {
			t.Fatal("the panic did not reach the search")
		}
	}()
	_, _ = s.Discover(context.Background(), DiscoverQuery{})
}
