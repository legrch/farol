package identity

import (
	"reflect"
	"testing"
)

func TestVerificationDisclosesOnlyTheBinding(t *testing.T) {
	state := VerificationState{Binding: Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: "7",
	}}
	if !state.Valid() || (VerificationState{}).Valid() {
		t.Fatal("expected a valid binding")
	}
	if reflect.TypeOf(state).NumField() != 1 {
		t.Fatal("unexpected fields beyond the binding")
	}
}
