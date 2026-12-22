package updater

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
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
