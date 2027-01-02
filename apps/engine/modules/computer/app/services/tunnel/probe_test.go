package tunnel

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// done waits for the result of the job a call answered.
func (s *served) done(probed *ProbeTunnelResult) Done {
	s.t.Helper()
	if probed.Refused != "" || probed.Job == 0 {
		s.t.Fatal(probed)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if got := s.observe(ObserveTunnelCommand{Next: true}).Done; got != nil {
			if got.Job != probed.Job {
				s.t.Fatal("another job", got.Job, probed.Job)
			}
			return *got
		}
	}
	s.t.Fatal("no result")
	return Done{}
}

func TestALongCallAnswersAJobAndDeliversThroughTheQueue(t *testing.T) {
	s := serve(t)
	probed := s.done(s.probe(ProbeTunnelCommand{
		Host:      host,
		Selection: tunnel.Selection{Path: "/picked"},
	}))
	if probed.End != endOK || probed.Probed.Executable.Path != "/client" || probed.Probed.Version != "1.0.0" || s.owner.selected[0].Expected != nil {
		t.Fatal(probed)
	}
	expected := tunnel.Executable{
		Path:   "/client",
		SHA256: "digest",
	}
	s.done(s.probe(ProbeTunnelCommand{
		Host: host,
		Selection: tunnel.Selection{
			Path:     "/client",
			Expected: &expected,
		},
	}))
	if got := s.owner.selected[1].Expected; got == nil || *got != expected {
		t.Fatal(got)
	}
	if calls := s.owner.said(); !slices.Equal(calls, []string{"probe", "probe"}) || s.builds != 1 {
		t.Fatal(calls, s.builds)
	}
}

// A client is chosen only where the connection's owner admits it: before its file
// is run and once more after it. A lost answer admits nothing.
func TestAChoiceOfAClientIsJudgedAroundItsProbe(t *testing.T) {
	picked := ProbeTunnelCommand{
		Host:      host,
		Selection: tunnel.Selection{Path: "/picked"},
	}
	for name, row := range map[string]struct {
		judge judge
		code  string
	}{
		"an unknown outcome": {judge{before: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"}, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"},
		"a lost answer":      {judge{fails: errors.New("lost")}, "SETTINGS_UNAVAILABLE"},
	} {
		s := serve(t)
		*s.judge = row.judge
		// It binds the backend to no host either: a start may still name another.
		if got := s.probe(picked); got.Refused != row.code || got.Job != 0 || len(s.owner.said()) != 0 || s.builds != 0 {
			t.Errorf("%s: %+v after %v, %d owners", name, got, s.owner.said(), s.builds)
		}
	}
	s := serve(t)
	s.judge.after = "CONNECTOR_STOP_REQUIRED"
	if done := s.done(s.probe(picked)); done.End != endRefused || done.Code != "CONNECTOR_STOP_REQUIRED" || done.Probed != (tunnel.Probed{}) {
		t.Fatalf("%+v", done)
	}
}

func TestAFailureKeepsItsClass(t *testing.T) {
	for _, c := range []struct {
		err  error
		end  end
		code string
	}{
		{failure.New(failure.Refused, "CONNECTOR_ALREADY_RUNNING"), endRefused, "CONNECTOR_ALREADY_RUNNING"},
		{failure.New(failure.Unavailable, "CONNECTOR_BUSY"), endRefused, "CONNECTOR_BUSY"},
		{failure.New(failure.Unknown, "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN"), endUnknown, "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN"},
		{failure.New(failure.Failed, "CONNECTOR_DOCTOR_FAILED"), endFailed, "CONNECTOR_DOCTOR_FAILED"},
		{errors.New("unclassified /private/text"), endUnknown, ""},
	} {
		if got := ended(c.err); got.End != c.end || got.Code != c.code {
			t.Error(c.err, got)
		}
	}
}

func TestOneHostForABackend(t *testing.T) {
	s := serve(t)
	s.owned()
	other := host
	other.Root = "/other"
	if got := s.probe(ProbeTunnelCommand{Host: other}); got.Refused != tunnel.CodeUnusable || len(s.owner.said()) != 0 {
		t.Fatal(got, s.owner.said())
	}
}

func TestNobodyJudgesUntilOneIsNamed(t *testing.T) {
	s := serve(t)
	s.judgedBy(nil)
	if got := s.probe(ProbeTunnelCommand{Host: host}); got.Refused != "SETTINGS_UNAVAILABLE" {
		t.Fatal(got)
	}
	if got := s.check("run"); got.Refused != "SETTINGS_UNAVAILABLE" || got.Evidence || len(s.owner.said()) != 0 {
		t.Fatal(got, s.owner.said())
	}
}
