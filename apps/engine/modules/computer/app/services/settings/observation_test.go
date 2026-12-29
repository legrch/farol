package settings

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestObservationCanBeSavedAfterTheConnectorSettles(t *testing.T) {
	saved := unsettled(t).With("connectors.secureMcp.generation", uint64(2))
	s, w := open(t, saved)
	cmd := SaveObservationCommand{State: "outcome_unknown", Updated: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)}
	var own *failure.Error
	if _, err := s.SaveObservation(context.Background(), cmd); !errors.As(err, &own) || own.Kind() != failure.Refused || own.Code() != codeUncertain {
		t.Fatal(err)
	}
	if w.file != saved {
		t.Fatal("refusal changed settings")
	}
	outcome(t, settle(t, s), Done, "")
	if _, err := s.SaveObservation(context.Background(), cmd); err != nil || !w.file.Flag("setup.chatgpt.outcomeUnknown") {
		t.Fatal(err, w.order())
	}
}

func TestObservationSavedOnceThroughTheWriter(t *testing.T) {
	w := &world{}
	s, _ := initialize(t, w)
	cmd := SaveObservationCommand{State: "outcome_unknown", Updated: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	save := func() {
		t.Helper()
		if _, err := s.SaveObservation(context.Background(), cmd); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if !w.file.Flag("setup.chatgpt.outcomeUnknown") {
		t.Fatal("unknown was cleared")
	}
	before := w.file
	s, _ = initialize(t, w)
	w.save = errors.New("refused")
	save()
	if w.file != before {
		t.Fatal("replayed")
	}
	cmd.Updated = cmd.Updated.Add(time.Second)
	var own *failure.Error
	if _, err := s.SaveObservation(context.Background(), cmd); !errors.As(err, &own) || own.Kind() != failure.Refused || own.Code() != "SETTINGS_NOT_SAVED" {
		t.Fatal(err)
	}
	w.save = nil
	w.submit = errors.New("uncertain")
	if _, err := s.SaveObservation(context.Background(), cmd); !errors.As(err, &own) || own.Kind() != failure.Unknown || own.Code() != "SETTINGS_WRITE_FAILED" {
		t.Fatal(err)
	}
}
