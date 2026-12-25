package connection

import (
	"context"
	"testing"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// runs is a document whose saved runtime is in that state.
func runs(state string) *document.Object {
	d := saved("tunnel")
	return d.With("connectors.secureMcp.runtime", document.New(
		document.Pair{Key: "state", Value: state},
		document.Pair{Key: "runtimeGeneration", Value: "run"},
		document.Pair{Key: "connectorGeneration", Value: d.Get("connectors.secureMcp.generation")},
		document.Pair{Key: "computerGeneration", Value: d.Get("computer.generation")},
		document.Pair{Key: "buildId", Value: "build"},
		document.Pair{Key: "observedAt", Value: "2026-01-01T00:00:00.000Z"},
	))
}

// unreadable is a document the connector rules cannot read.
func unreadable() *document.Object {
	return saved("tunnel").With("connectors.secureMcp.generation", "none")
}

func (s *Service) begunChecks() int {
	s.mu.lock()
	defer s.mu.unlock()
	return s.checks
}

func TestAnotherClientIsJudgedByTheSettingsAndTheRunningOne(t *testing.T) {
	for name, row := range map[string]struct {
		document *document.Object
		running  bool
		probed   bool
		want     string
	}{
		"nothing is open":           {saved("tunnel"), false, true, ""},
		"unknown, before the probe": {runs("outcome_unknown"), true, false, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
		"running, before the probe": {runs("ready"), true, false, ""},
		"running, after the probe":  {runs("ready"), true, true, "CONNECTOR_STOP_REQUIRED"},
		"unreadable settings":       {unreadable(), false, true, "SETTINGS_UNAVAILABLE"},
	} {
		w := &world{document: row.document}
		w.state.Running = row.running
		got, err := serve(t, w).Client(context.Background(), ClientQuery{Probed: row.probed})
		if err != nil || got.Refused != row.want {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	s := serve(t, &world{})
	s.deps.Records = noRecords{s.deps.Records}
	if got, err := s.Client(context.Background(), ClientQuery{}); err != nil || got.Refused != "SETTINGS_UNAVAILABLE" {
		t.Fatal(got, err)
	}
}

// noRecords shows no document at all.
type noRecords struct{ Records }

func (noRecords) Current(context.Context) *document.Object { return nil }

func TestACheckIsAdmittedForTheReadyRuntimeAlone(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		document *document.Object
		asked    string
		want     string
	}{
		"ready":               {runs("ready"), "run", ""},
		"unknown":             {runs("outcome_unknown"), "run", "CONNECTOR_APP_VERIFICATION_NOT_READY"},
		"none":                {saved("tunnel"), "", "CONNECTOR_APP_VERIFICATION_NOT_READY"},
		"another was shown":   {runs("ready"), "old", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"},
		"unreadable settings": {unreadable(), "run", "SETTINGS_UNAVAILABLE"},
	} {
		s := serve(t, &world{document: row.document})
		got, err := s.Admit(ctx, AdmitQuery{Runtime: row.asked})
		if err != nil || got.Refused != row.want || s.begunChecks() != 0 {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// A healthy sample, and one that is no evidence, ask nothing more of the tunnel.
func TestOnlyAFailedSampleBeginsACheckOfTheSupervision(t *testing.T) {
	seen := connector.ObserveTunnel
	for name, row := range map[string]struct {
		document *document.Object
		sample   connector.HealthSample
		want     JudgeResult
		checks   int
	}{
		"healthy": {runs("ready"), connector.HealthSample{Runtime: "run", Seen: seen("run", false, false), Ready: true, Polled: "run"},
			JudgeResult{Evidence: true}, 0},
		"not ready": {runs("ready"), connector.HealthSample{Runtime: "run", Seen: seen("run", false, false)},
			JudgeResult{Refused: "CONNECTOR_DOCTOR_FAILED", Evidence: true}, 1},
		"exited": {runs("ready"), connector.HealthSample{Runtime: "run", Seen: seen("run", true, true)},
			JudgeResult{Refused: "CONNECTOR_TUNNEL_EXITED", Evidence: true}, 1},
		"unknown": {runs("ready"), connector.HealthSample{Runtime: "run", Seen: seen("run", true, false)},
			JudgeResult{Refused: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", Evidence: true}, 1},
		"withdrawn meanwhile": {saved("tunnel"), connector.HealthSample{Runtime: "run"},
			JudgeResult{Refused: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"}, 0},
		"unreadable settings": {unreadable(), connector.HealthSample{Runtime: "run"},
			JudgeResult{Refused: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"}, 0},
	} {
		s := serve(t, &world{document: row.document})
		got, err := s.Judge(context.Background(), JudgeCommand{Sample: row.sample})
		if err != nil || *got != row.want || s.begunChecks() != row.checks {
			t.Errorf("%s: %+v %v, %d checks", name, got, err, s.begunChecks())
		}
	}
}

// A command that checks holds the slot and is served until its answer: what it
// found failed is followed up once, after both, and by the timer where the word
// of the answer is lost.
func TestAFailedSampleIsFollowedUpOnceTheCommandIsOver(t *testing.T) {
	ctx := context.Background()
	exited := JudgeCommand{Sample: connector.HealthSample{Runtime: "run", Seen: connector.ObserveTunnel("run", true, true)}}
	begin := func(t *testing.T) (*world, *Service) {
		w := &world{document: runs("ready"), busy: true, configuring: true}
		s := serve(t, w)
		for range 2 {
			if got, err := s.Judge(ctx, exited); err != nil || got.Refused != "CONNECTOR_TUNNEL_EXITED" {
				t.Fatal(got, err)
			}
		}
		return w, s
	}
	answered := func(t *testing.T, s *Service, want int, when string) {
		t.Helper()
		if _, err := s.Commanded(ctx, CommandedCommand{Answered: true}); err != nil || s.begunChecks() != want {
			t.Fatalf("%s: %v, %d checks", when, err, s.begunChecks())
		}
	}
	t.Run("answered", func(t *testing.T) {
		w, s := begin(t)
		answered(t, s, 0, "another command, while the slot is held")
		w.set(func() { w.busy = false })
		answered(t, s, 0, "another command, while this one is served")
		w.set(func() { w.configuring = false })
		answered(t, s, 1, "over")
		w.reports <- nil
		until(t, s, 0)
		answered(t, s, 0, "nothing more is owed")
	})
	t.Run("the word is lost", func(t *testing.T) {
		w, s := begin(t)
		w.set(func() { w.busy, w.configuring = false, false })
		w.times <- time.Time{}
		w.reports <- nil
		until(t, s, 0)
		answered(t, s, 0, "the timer's check was the owed one")
	})
	t.Run("closed", func(t *testing.T) {
		w, s := begin(t)
		if _, err := s.Close(ctx, CloseCommand{}); err != nil {
			t.Fatal(err)
		}
		w.set(func() { w.busy, w.configuring = false, false })
		answered(t, s, 0, "after the close")
	})
}

// until waits for that many checks under way.
func until(t *testing.T, s *Service, want int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); s.begunChecks() != want; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(s.begunChecks())
		}
	}
}
