package settings

import (
	"errors"
	"strings"
	"testing"
)

func TestObserve(t *testing.T) {
	d := rich(t)
	seen := Sighting{State: "authenticated", Profile: "p", RuntimeGeneration: "r", BuildID: strings.Repeat("c", 64), Protocol: "v"}
	next := made(t, Observe(seen, docTime, false), d)
	if !next.Flag("setup.chatgpt.configured") || next.Count("setup.chatgpt.verified.configRevision") != 1 || next.Count("revision") != 11 {
		t.Fatal("authenticated")
	}
	unknown := d.With("setup.chatgpt.outcomeUnknown", true)
	if !made(t, Observe(Sighting{State: "signed_out"}, docTime, true), unknown).Flag("setup.chatgpt.outcomeUnknown") {
		t.Fatal("a returning window settled an unknown outcome")
	}
	if made(t, Observe(Sighting{State: "signed_out"}, docTime, false), unknown).Flag("setup.chatgpt.outcomeUnknown") {
		t.Fatal("an explicit check keeps nothing")
	}
	for _, state := range []string{"unreachable", "unsupported", "outcome_unknown"} {
		made(t, Observe(Sighting{State: state}, docTime, false), d)
	}
	if _, err := Observe(Sighting{State: "other"}, docTime, false)(d); !errors.Is(err, InputInvalid) {
		t.Fatal(err)
	}
}
