package assembly

import (
	"errors"
	"testing"
)

func TestLazyBuildsOnFirstUseAndKeepsTheComponent(t *testing.T) {
	var kept Lazy[*part]
	builds := 0
	build := func() (*part, error) { builds++; return &part{builds}, nil }
	first, err := kept.Get(build)
	second, again := kept.Get(build)
	if err != nil || again != nil || builds != 1 || first != second || first.made != 1 {
		t.Fatalf("builds %d, components %v %v, errors %v %v", builds, first, second, err, again)
	}
}

func TestLazyKeepsTheFirstFailureAndNeverBuildsAgain(t *testing.T) {
	var kept Lazy[*part]
	failure := errors.New("open refused")
	builds := 0
	build := func() (*part, error) {
		builds++
		if builds == 1 {
			return &part{builds}, failure
		}
		return &part{builds}, nil
	}
	for range 2 {
		value, err := kept.Get(build)
		if value != nil || err != failure || builds != 1 {
			t.Fatalf("value %v, error %v, builds %d", value, err, builds)
		}
	}
}

func TestLazyRefusesAComponentThatNeedsItself(t *testing.T) {
	var kept Lazy[part]
	var build func() (part, error)
	build = func() (part, error) { return kept.Get(build) }
	want := "assembly: a component needs itself while it is built: assembly.part"
	if got := recovered(func() { _, _ = kept.Get(build) }); got != want {
		t.Fatalf("panic = %v, want %q", got, want)
	}
}
