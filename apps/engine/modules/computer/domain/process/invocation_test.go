package process

import "testing"

func TestInvocationCloneIsIndependent(t *testing.T) {
	original := Invocation{
		RuntimeID: "runtime",
		Arguments: []string{"-c", "true"},
		Input:     []byte("in"),
	}
	clone := original.Clone()
	clone.Arguments[0], clone.Input[0] = "changed", 'X'
	if original.Arguments[0] != "-c" || original.Input[0] != 'i' || clone.RuntimeID != "runtime" {
		t.Fatal("clone shares its slices", original, clone)
	}
}
