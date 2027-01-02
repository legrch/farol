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
	if polling, refused := s.SampleHealth(t.Context(), "run"); polling != s.owner.polled || refused != "" {
		t.Fatal(polling, refused)
	}
	s.judge.judged = capabilityport.TunnelJudgement{Refused: "CONNECTOR_DOCTOR_FAILED"}
	if polling, refused := s.SampleHealth(t.Context(), "run"); polling != nil || refused != "CONNECTOR_DOCTOR_FAILED" {
		t.Fatal(polling, refused)
	}
	s.judge.lost = errors.New("lost")
	if _, refused := s.SampleHealth(t.Context(), "run"); refused != tunnel.CodeUnjudged {
		t.Fatal(refused)
	}
}
