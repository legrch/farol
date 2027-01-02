//go:build darwin || linux

package child

import (
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// The end of its input is how an engine is told to leave; told twice, it is
// told once.
func TestAnEngineLeavesAtTheEndOfItsInput(t *testing.T) {
	engine, _ := start(t, "willing")
	if _, err := engine.Greet(within(t)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-engine.Exited():
		t.Fatal("it left before the end of its input")
	default:
	}
	engine.CloseInput()
	engine.CloseInput()
	if got := exit(t, engine); got != (clientport.EngineExit{}) {
		t.Fatalf("it left with %+v", got)
	}
}
