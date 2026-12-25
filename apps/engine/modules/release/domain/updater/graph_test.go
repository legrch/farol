package updater

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

type selfCaused struct{}

func (*selfCaused) Error() string   { return "self caused" }
func (c *selfCaused) Unwrap() error { return c }

func TestWalkReadsCausesInTheOrderOfErrorsAs(t *testing.T) {
	a, b, c := errors.New("a"), errors.New("b"), errors.New("c")
	wrapped := fmt.Errorf("w: %w", a)
	left := errors.Join(wrapped, b)
	root := errors.Join(left, c)
	var seen []error
	complete := Walk(root, func(e error) bool { seen = append(seen, e); return true })
	if want := []error{root, left, wrapped, a, b, c}; !complete || !slices.Equal(seen, want) {
		t.Fatalf("complete %v, seen %q", complete, seen)
	}
	seen = nil
	if !Walk(root, func(e error) bool { seen = append(seen, e); return e != wrapped }) || len(seen) != 3 {
		t.Fatalf("the walk passed its stop: %q", seen)
	}
}

func TestWalkStopsAtTheBudget(t *testing.T) {
	causes := func(n int) error {
		all := make([]error, n)
		for i := range all {
			all[i] = context.Canceled
		}
		return errors.Join(all...)
	}
	for _, c := range []struct {
		name     string
		err      error
		visited  int
		complete bool
	}{
		{"nil", nil, 0, true},
		{"at the budget", causes(127), 128, true},
		{"beyond the budget", causes(128), 128, false},
		{"cycle", &selfCaused{}, 128, false},
	} {
		visited := 0
		if complete := Walk(c.err, func(error) bool { visited++; return true }); complete != c.complete || visited != c.visited {
			t.Fatalf("%s: complete %v after %d", c.name, complete, visited)
		}
	}
}

type wide []error

func (wide) Error() string     { return "wide" }
func (w wide) Unwrap() []error { return w }

// The budget bounds what is queued, not only what is visited.
func TestWalkQueuesNoMoreThanTheBudget(t *testing.T) {
	join := make(wide, 100_000)
	self := make(wide, 100_000)
	for i := range join {
		join[i], self[i] = context.Canceled, self
	}
	for name, err := range map[string]error{"wide join": join, "wide self reference": self} {
		var before, after runtime.MemStats
		visited := 0
		runtime.ReadMemStats(&before)
		complete := Walk(err, func(error) bool { visited++; return true })
		runtime.ReadMemStats(&after)
		if complete || visited != 128 {
			t.Fatalf("%s: complete %v after %d", name, complete, visited)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 64<<10 {
			t.Fatalf("%s: the walk allocated %d bytes", name, used)
		}
	}
}

// Truncation drops only what the budget could never reach.
func TestWalkKeepsItsOrderWhenItTruncates(t *testing.T) {
	children := make(wide, 100)
	for i := range children {
		children[i] = fmt.Errorf("%d: %w", i, context.Canceled)
	}
	later := errors.New("later")
	var seen, want []error
	root := wide{children, later}
	want = append(want, root, children)
	for _, c := range children {
		want = append(want, c, context.Canceled)
	}
	if Walk(root, func(e error) bool { seen = append(seen, e); return true }) || len(seen) != 128 {
		t.Fatalf("seen %d", len(seen))
	}
	for i, e := range seen {
		if e.Error() != want[i].Error() {
			t.Fatalf("node %d is %q, want %q", i, e, want[i])
		}
	}
}

// A missing cause is reported as nil, and a typed-nil pointer is never unwrapped.
func TestWalkReportsMissingCausesAndStopsAtTypedNil(t *testing.T) {
	var typedNil *Failure
	for _, c := range []struct {
		name string
		err  error
		want int
	}{
		{"nil child", wide{nil}, 2},
		{"empty join", wide{}, 2},
		{"typed nil", typedNil, 1},
	} {
		visited := 0
		if !Walk(c.err, func(error) bool { visited++; return true }) || visited != c.want {
			t.Fatalf("%s: %d", c.name, visited)
		}
	}
	if typedNil.Unwrap() != nil {
		t.Fatal("a nil failure has a cause")
	}
}

type nilCause struct{}

func (*nilCause) Error() string   { return "nil cause" }
func (c *nilCause) Unwrap() error { return nil }

type unsafeWrap struct{ cause error }

func (*unsafeWrap) Error() string   { return "unsafe wrap" }
func (w *unsafeWrap) Unwrap() error { return w.cause }

type loud struct{}

func (*loud) Error() string  { panic("Error was called") }
func (*loud) String() string { panic("String was called") }

// Only a typed-nil pointer is hollow, and telling it calls nothing on the value.
func TestHollowIsATypedNilPointerOnly(t *testing.T) {
	var foreign *unsafeWrap
	var silent *loud
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"foreign typed nil", foreign, true},
		{"typed nil with methods", silent, true},
		{"pointer", &loud{}, false},
		{"value", context.DeadlineExceeded, false},
		{"slice", wide{}, false},
		{"nil slice", wide(nil), false},
	} {
		if got := hollow(c.err); got != c.want {
			t.Fatalf("%s: hollow %v", c.name, got)
		}
	}
	if !Walk(foreign, func(error) bool { return true }) {
		t.Fatal("a typed nil left the walk incomplete")
	}
}

// One predicate answers for the nodes that classify themselves.
func TestVerdictAnswersOnlyForClassifyingNodes(t *testing.T) {
	var nilFailure *Failure
	var nilForeign *nilCause
	for _, c := range []struct {
		name              string
		err               error
		unknown, answered bool
	}{
		{"nil", nil, false, false},
		{"foreign", errors.New("x"), false, false},
		{"certain", &Failure{}, false, true},
		{"uncertain", &Failure{uncertain: true}, true, true},
		{"typed nil", nilFailure, true, true},
		{"typed nil foreign", nilForeign, true, true},
		{"probe input", &release.ProcessProbeFailure{Kind: release.ProcessProbeInput}, false, true},
		{"probe cleanup", &release.ProcessProbeFailure{Kind: release.ProcessProbeCleanupUnknown}, true, true},
		{"recovery", &release.HelperRecoveryFailure{}, false, true},
		{"recovery internal", &release.HelperRecoveryFailure{Internal: true}, true, true},
	} {
		if unknown, answered := Verdict(c.err); unknown != c.unknown || answered != c.answered {
			t.Fatalf("%s: %v %v", c.name, unknown, answered)
		}
	}
}
