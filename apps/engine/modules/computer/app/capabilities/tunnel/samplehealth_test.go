package tunnel

import (
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestSampledHealthIsTheCheckOfTheDesktop(t *testing.T) {
	s := serve(t)
	s.owned()
	s.owner.ready, s.owner.polled = true, &tunnel.Polling{RuntimeGeneration: "run"}
	if result := s.SampleHealth(t.Context(), "run"); result.Polling != s.owner.polled || result.Code != "" {
		t.Fatal(result.Polling, result.Code)
	}
	s.judge.judged = capabilityport.TunnelJudgement{Refused: "CONNECTOR_DOCTOR_FAILED"}
	if result := s.SampleHealth(t.Context(), "run"); result.Polling != nil || result.Code != "CONNECTOR_DOCTOR_FAILED" {
		t.Fatal(result.Polling, result.Code)
	}
	s.judge.lost = errors.New("lost")
	if result := s.SampleHealth(t.Context(), "run"); result.Code != tunnel.CodeUnjudged {
		t.Fatal(result.Code)
	}
}
