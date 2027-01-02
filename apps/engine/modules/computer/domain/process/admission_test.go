package process

import (
	"reflect"
	"testing"
)

func TestLaunchIdentity(t *testing.T) {
	intent := completion().Intent
	if !intent.Seal.Valid() || !intent.Same(intent) {
		t.Fatal(intent)
	}
	changed := intent
	changed.Seal.Cwd = "/outside"
	if changed.Seal.Valid() || intent.Same(changed) {
		t.Fatal("crossed workspace")
	}
	v := Invocation{
		RuntimeID:   "runtime",
		SessionID:   "session",
		ModelID:     "model",
		AdmissionID: "admission",
		Arguments:   []string{"hello"},
	}
	if !v.Valid() || !reflect.DeepEqual(v, v.Clone()) {
		t.Fatal(v)
	}
	other := v.Clone()
	other.Arguments[0] = "bad\x00"
	if other.Valid() || v.Arguments[0] != "hello" {
		t.Fatal("invalid arguments")
	}
}
