package tunnel

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The owner's check samples nothing it was not admitted to, reads the counters
// of a ready tunnel alone, and answers a refusal by what it is worth.
func TestACheckIsSampledOnceAndJudgedByTheConnectionsOwner(t *testing.T) {
	count := uint64(3)
	running := tunnel.State{
		Running:           true,
		RuntimeGeneration: "run",
	}
	seen := connector.ObserveTunnel("run", false, false)
	for name, row := range map[string]struct {
		judge  judge
		ready  bool
		code   string
		calls  []string
		sample *connector.HealthSample
	}{
		"not admitted": {judge{admit: "CONNECTOR_APP_VERIFICATION_NOT_READY"}, true,
			"CONNECTOR_APP_VERIFICATION_NOT_READY", []string{}, nil},
		"healthy": {judge{judged: capabilityport.TunnelJudgement{Evidence: true}}, true,
			"", []string{"ready", "polling"}, &connector.HealthSample{
				Runtime: "run",
				Seen:    seen,
				Ready:   true,
				Polled:  "run",
			}},
		"failed": {judge{judged: capabilityport.TunnelJudgement{
			Refused:  "CONNECTOR_DOCTOR_FAILED",
			Evidence: true,
		}}, false,
			"CONNECTOR_DOCTOR_FAILED", []string{"ready"}, &connector.HealthSample{
				Runtime: "run",
				Seen:    seen,
			}},
		"no evidence": {judge{judged: capabilityport.TunnelJudgement{Refused: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"}}, false,
			"CONNECTOR_APP_VERIFICATION_STATE_CHANGED", []string{"ready"}, &connector.HealthSample{
				Runtime: "run",
				Seen:    seen,
			}},
	} {
		s := serve(t)
		s.owned()
		*s.judge = row.judge
		s.owner.state, s.owner.ready = running, row.ready
		s.owner.polled = &tunnel.Polling{
			RuntimeGeneration: "run",
			Cycles:            &count,
		}
		got := s.check("run")
		if got.Refused != row.code || got.Evidence != row.judge.judged.Evidence || !slices.Equal(s.owner.said(), row.calls) || !slices.Equal(s.judge.asked, []string{"run"}) {
			t.Errorf("%s: %+v after %v of %v", name, got, s.owner.said(), s.judge.asked)
		}
		if (row.sample == nil) != (len(s.judge.samples) == 0) || row.sample != nil && !reflect.DeepEqual(s.judge.samples[0], *row.sample) {
			t.Errorf("%s: judged %+v", name, s.judge.samples)
		}
		if row.code != "" {
			continue
		}
		if !got.Ready || got.Verdict != connector.TransportHealthy || got.Polling != s.owner.polled || !got.State.Running {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A judge that is lost is no refusal: nothing is said of the check.
func TestALostJudgeIsNoRefusal(t *testing.T) {
	lost := errors.New("lost")
	for _, row := range []judge{{fails: lost}, {lost: lost}} {
		s := serve(t)
		*s.judge = row
		if got, err := s.Check(t.Context(), "run"); got != nil || !errors.Is(err, lost) {
			t.Fatal(got, err)
		}
	}
}

// The transport rows of the desktop rule this replaced.
func TestACheckJudgesTheSupervisedRuntime(t *testing.T) {
	var table struct {
		Cases []struct {
			Name  string `json:"name"`
			Op    string `json:"op"`
			Input struct {
				Terminal *struct {
					State             string `json:"state"`
					RuntimeGeneration string `json:"runtimeGeneration"`
				} `json:"terminal"`
				RuntimeGeneration string `json:"runtimeGeneration"`
				Healthy           bool   `json:"healthy"`
			} `json:"input"`
			Answer struct {
				Verdict string `json:"verdict"`
			} `json:"answer"`
		} `json:"cases"`
	}
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/connector-verdict-cases.json")
	if err != nil || json.Unmarshal(raw, &table) != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, row := range table.Cases {
		if row.Op != "transport" {
			continue
		}
		ran++
		s := serve(t)
		s.owned()
		s.owner.ready = row.Input.Healthy
		ready := row.Input.Healthy
		if terminal := row.Input.Terminal; terminal != nil {
			s.owner.state = tunnel.State{
				Running:           true,
				RuntimeGeneration: terminal.RuntimeGeneration,
			}
			if terminal.State != "running" {
				s.owner.state.Exit = &tunnel.Exit{Exited: terminal.State == "exited"}
			}
			// Another generation than the one sampled is never ready.
			ready = ready && terminal.RuntimeGeneration == row.Input.RuntimeGeneration
		}
		got := s.check(row.Input.RuntimeGeneration)
		if got.Ready != ready || string(got.Verdict) != row.Answer.Verdict {
			t.Error(row.Name, got.Ready, got.Verdict)
		}
		// The readiness is never told without the connection's owner.
		if !slices.Equal(s.judge.asked, []string{row.Input.RuntimeGeneration}) || len(s.judge.samples) != 1 {
			t.Error(row.Name, s.judge.asked, s.judge.samples)
		}
	}
	if ran == 0 {
		t.Fatal("no rows")
	}
}
