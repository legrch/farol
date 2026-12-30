package connection

import (
	"context"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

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

func TestTunnelJudgeCarriesTheOwnersRefusal(t *testing.T) {
	judge := TunnelJudge{Owner: serve(t, &world{document: unreadable()})}
	ctx := context.Background()
	if client, err := judge.Client(ctx, true); err != nil || client.Refused != codeUnavailable {
		t.Fatal(client, err)
	}
	if admission, err := judge.Admit(ctx, "run"); err != nil || admission.Refused != codeUnavailable {
		t.Fatal(admission, err)
	}
	if answer, err := judge.Judge(ctx, connector.HealthSample{}); err != nil || answer.Refused != string(connector.RefusedAppChanged) || answer.Evidence {
		t.Fatal(answer, err)
	}
}
