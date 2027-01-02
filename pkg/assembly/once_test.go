package assembly

import "testing"

type part struct {
	made int
}

// recovered returns what run panicked with.
func recovered(run func()) (value any) {
	defer func() { value = recover() }()
	run()
	return nil
}

func TestOnceBuildsOnFirstUseAndKeepsTheComponent(t *testing.T) {
	var kept Once[*part]
	builds := 0
	build := func() *part { builds++; return &part{builds} }
	if builds != 0 {
		t.Fatal("built before the first Get")
	}
	first, second := kept.Get(build), kept.Get(build)
	if builds != 1 || first != second || first.made != 1 {
		t.Fatalf("builds %d, components %v %v", builds, first, second)
	}
	var other Once[*part]
	if other.Get(build) == first || builds != 2 {
		t.Fatal("two keepers share one component")
	}
}

func TestOnceRefusesAComponentThatNeedsItself(t *testing.T) {
	var kept Once[*part]
	var build func() *part
	build = func() *part { return kept.Get(build) }
	want := "assembly: a component needs itself while it is built: *assembly.part"
	if got := recovered(func() { kept.Get(build) }); got != want {
		t.Fatalf("panic = %v, want %q", got, want)
	}
}

func TestOnceBuildsOneComponentFromAnother(t *testing.T) {
	var inner Once[int]
	var outer Once[int]
	got := outer.Get(func() int { return inner.Get(func() int { return 2 }) + 1 })
	if got != 3 || inner.Get(func() int { return 9 }) != 2 {
		t.Fatal(got)
	}
}
