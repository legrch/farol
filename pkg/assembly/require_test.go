package assembly

import (
	"fmt"
	"strings"
	"testing"
)

func TestRequireNamesTheFirstAbsentOwner(t *testing.T) {
	ready := Part{
		Name:    "a journal",
		Present: true,
	}
	if err := Require(ready, Part{
		Name:     "an optional owner",
		Optional: true,
	}); err != nil {
		t.Fatal(err)
	}
	err := Require(ready, Part{Name: "a reader"}, Part{Name: "a writer"})
	if err == nil || err.Error() != "the engine requires a reader at startup" {
		t.Fatal(err)
	}
}

type inputs struct {
	Name   string
	Reader fmt.Stringer
	Clock  func()
	Record *Part
	Rows   []string
	Secret []byte
	Index  map[string]int
	Slots  chan struct{}
	hidden *Part
}

func TestCompleteReturnsInputsThatAreAllSet(t *testing.T) {
	set := inputs{
		Reader: &strings.Builder{},
		Clock:  func() {},
		Record: &Part{},
		Rows:   []string{},
		Secret: []byte{1},
		Index:  map[string]int{},
		Slots:  make(chan struct{}),
	}
	if got := Complete(set); got.Record != set.Record || got.Reader != set.Reader {
		t.Fatal(got)
	}
}

func TestCompleteNamesEveryAbsentInput(t *testing.T) {
	want := "github.com/legrch/farol/pkg/assembly: missing Reader, Clock, Record, Rows, Secret, Index, Slots"
	if got := recovered(func() { Complete(inputs{Secret: []byte{}}) }); got != want {
		t.Fatalf("panic = %v, want %q", got, want)
	}
	var typed *strings.Builder
	got := recovered(func() { Complete(inputs{Reader: typed}) })
	if message, ok := got.(string); !ok || !strings.Contains(message, "Reader") {
		t.Fatalf("a nil pointer behind an interface passed: %v", got)
	}
}
