package sighting

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestObserve(t *testing.T) {
	d := documentfixture.Rich(t)
	seen := Sighting{
		State:             "authenticated",
		Profile:           "p",
		RuntimeGeneration: "r",
		BuildID:           strings.Repeat("c", 64),
		Protocol:          "v",
	}
	next := documentfixture.Made(t, Observe(seen, documentfixture.Time, false), d)
	if !next.Flag("setup.chatgpt.configured") || next.Count("setup.chatgpt.verified.configRevision") != 1 || next.Count("revision") != 11 {
		t.Fatal("authenticated")
	}
	unknown := d.With("setup.chatgpt.outcomeUnknown", true)
	if !documentfixture.Made(t, Observe(Sighting{State: "signed_out"}, documentfixture.Time, true), unknown).Flag("setup.chatgpt.outcomeUnknown") {
		t.Fatal("a returning window settled an unknown outcome")
	}
	if documentfixture.Made(t, Observe(Sighting{State: "signed_out"}, documentfixture.Time, false), unknown).Flag("setup.chatgpt.outcomeUnknown") {
		t.Fatal("an explicit check keeps nothing")
	}
	for _, state := range []string{"unreachable", "unsupported", "outcome_unknown"} {
		documentfixture.Made(t, Observe(Sighting{State: state}, documentfixture.Time, false), d)
	}
	if _, err := Observe(Sighting{State: "other"}, documentfixture.Time, false)(d); !errors.Is(err, domain.ErrSettingsInput) {
		t.Fatal(err)
	}
}

func TestAStatedObservationIsRead(t *testing.T) {
	seen, err := Of(document.New(document.Pair{
		Key:   "state",
		Value: "authenticated",
	}, document.Pair{
		Key:   "profile",
		Value: "p",
	},
		document.Pair{
			Key:   "runtimeGeneration",
			Value: "r",
		}, document.Pair{
			Key:   "buildId",
			Value: "b",
		}, document.Pair{
			Key:   "protocol",
			Value: "v",
		}))
	if err != nil || seen != (Sighting{
		State:             "authenticated",
		Profile:           "p",
		RuntimeGeneration: "r",
		BuildID:           "b",
		Protocol:          "v",
	}) {
		t.Fatal(seen, err)
	}
	if _, err := Of(nil); err == nil {
		t.Fatal("something was seen in nothing")
	}
}
