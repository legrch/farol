package tunnel

import (
	"strings"
	"testing"

	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func healthOf(t *testing.T, read *tunnel.Health, want string) {
	t.Helper()
	answers(t, call(t, &recorder{observed: tunnelsvc.ObserveTunnelResult{Health: read}}, observe, `{"health":true}`), `{`+still+want+`}`)
}

func TestHealthKeepsOnlyASnapshotTheWireAdmits(t *testing.T) {
	observed, status, failed := uint64(12), uint64(503), "timeout"
	read := &tunnel.Health{
		RuntimeGeneration:  "generation",
		ExpectedInstanceID: "instance-A",
		Snapshot: &connection.Sample{
			SnapshotAtMillis:       20,
			RuntimeInstanceID:      "instance-A",
			RuntimeStartedAtMillis: 10,
			RuntimeLifecycle:       "running",
			Live:                   true,
			ControlPlane: &connection.ControlPlane{
				Status:           "ok",
				State:            "polling",
				ObservedAtMillis: &observed,
				Details: &connection.ControlPlaneDetails{
					LastAttemptMillis:     &observed,
					LastSuccessMillis:     &observed,
					LastErrorMillis:       &observed,
					NextRetryMillis:       &observed,
					ConsecutiveFailures:   4,
					CurrentPollAgeSeconds: 60,
					ConfiguredWaitSeconds: 0.000000001,
					EffectiveWaitSeconds:  1.5,
					FailureCategory:       &failed,
					HTTPStatus:            &status,
				},
			},
			ResponseDelivery: &connection.Delivery{
				Status:           "ok",
				State:            "idle",
				Limited:          true,
				ObservedAtMillis: &observed,
				Details: &connection.DeliveryDetails{
					InProgress:          1,
					Attempts:            2,
					Retries:             3,
					Accepted:            4,
					Completed:           5,
					TerminalFailures:    6,
					LastAcceptedMillis:  &observed,
					LastCompletedMillis: &observed,
					LastFailureMillis:   &observed,
					Disposition:         "accepted",
					FailureCategory:     &failed,
					HTTPStatus:          &status,
				},
			},
		},
	}
	const instance = `,"health":{"runtimeGeneration":"generation","expectedInstanceId":"instance-A"`
	healthOf(t, read, instance+`,"snapshot":{"snapshotAtMillis":"20","runtimeInstanceId":"instance-A","runtimeStartedAtMillis":"10","runtimeLifecycle":"running",`+
		`"runtimeLimited":false,"live":true,"ready":false,"truncated":false,`+
		`"controlPlane":{"status":"ok","state":"polling","limited":false,"observedAtMillis":"12","details":{"lastAttemptMillis":"12","lastSuccessMillis":"12",`+
		`"lastErrorMillis":"12","nextRetryMillis":"12","consecutiveFailures":"4","currentPollAgeSeconds":"60","configuredWaitSeconds":"0.000000001",`+
		`"effectiveWaitSeconds":"1.5","deadlineSeconds":"0","failureCategory":"timeout","httpStatus":503}},`+
		`"responseDelivery":{"status":"ok","state":"idle","limited":true,"observedAtMillis":"12","details":{"inProgress":"1","attempts":"2","retries":"3",`+
		`"accepted":"4","completed":"5","terminalFailures":"6","lastAcceptedMillis":"12","lastCompletedMillis":"12","lastFailureMillis":"12",`+
		`"disposition":"accepted","failureCategory":"timeout","httpStatus":503}}}}`)
	for name, spoil := range map[string]func(*connection.Sample){
		"a lifecycle":       func(s *connection.Sample) { s.RuntimeLifecycle = "unnamed" },
		"an instance":       func(s *connection.Sample) { s.RuntimeInstanceID = strings.Repeat("a", 129) },
		"a negative second": func(s *connection.Sample) { s.ControlPlane.Details.DeadlineSeconds = -1 },
		"a disposition":     func(s *connection.Sample) { s.ResponseDelivery.Details.Disposition = "" },
	} {
		t.Run(name, func(t *testing.T) {
			spoiled, control, delivery := *read.Snapshot, *read.Snapshot.ControlPlane, *read.Snapshot.ResponseDelivery
			controlled, delivered := *control.Details, *delivery.Details
			control.Details, delivery.Details = &controlled, &delivered
			spoiled.ControlPlane, spoiled.ResponseDelivery = &control, &delivery
			spoil(&spoiled)
			healthOf(t, &tunnel.Health{
				RuntimeGeneration:  "generation",
				ExpectedInstanceID: "instance-A",
				Snapshot:           &spoiled,
			}, instance+`}`)
		})
	}
	healthOf(t, &tunnel.Health{
		RuntimeGeneration:  "generation",
		ExpectedInstanceID: "instance-A",
	}, instance+`}`)
	// An absent read has no value.
	healthOf(t, nil, ``)
}

func TestPollingIsSpelledWithWhatWasReported(t *testing.T) {
	count := uint64(3)
	for want, read := range map[string]*tunnel.Polling{
		``: nil,
		`,"polling":{"runtimeGeneration":"g","samples":{"errors":"3"}}`: {
			RuntimeGeneration: "g",
			Errors:            &count,
		},
		`,"polling":{"runtimeGeneration":"g","samples":{"cycles":"3","errors":"3","lastSuccessMillis":"3"}}`: {
			RuntimeGeneration: "g",
			Cycles:            &count,
			Errors:            &count,
			LastSuccessMillis: &count,
		},
	} {
		answers(t, call(t, &recorder{observed: tunnelsvc.ObserveTunnelResult{Polling: read}}, observe, `{"polling":true}`), `{`+still+want+`}`)
	}
}

func TestAStateIsSpelledWithItsExit(t *testing.T) {
	code, large := 7, 1<<40
	for want, state := range map[string]tunnel.Snapshot{
		`{` + still + `}`: {},
		`{"state":{"running":true,"unresolved":true,"runtimeGeneration":"run","stops":"2","revision":"3"}}`: {
			State: tunnel.State{
				Running:           true,
				Unresolved:        true,
				RuntimeGeneration: "run",
			},
			Stops:    2,
			Revision: 3,
		},
		`{"state":{"running":false,"unresolved":false,"exit":{"exited":true,"code":7},"stops":"0","revision":"0"}}`: {
			State: tunnel.State{Exit: &tunnel.Exit{
				Exited: true,
				Code:   &code,
			}}},
		// A code that cannot be one is left out.
		`{"state":{"running":false,"unresolved":false,"exit":{"exited":true,"signal":"SIGKILL"},"stops":"0","revision":"0"}}`: {
			State: tunnel.State{Exit: &tunnel.Exit{
				Exited: true,
				Code:   &large,
				Signal: "SIGKILL",
			}}},
	} {
		answers(t, call(t, &recorder{observed: tunnelsvc.ObserveTunnelResult{State: state}}, observe, `{}`), want)
	}
}

func TestTheNextItemIsSpelled(t *testing.T) {
	code := 7
	for want, seen := range map[string]tunnelsvc.ObserveTunnelResult{
		`"done":{"job":"1","status":"ok","canonicalPath":"/client","sha256":"digest","version":"1.0.0"}`: {Done: &tunnelsvc.Done{
			Job: 1,
			End: "ok",
			Probed: tunnel.Probed{
				Executable: tunnel.Executable{
					Path:   "/client",
					SHA256: "digest",
				},
				Version: "1.0.0",
			},
		}},
		`"done":{"job":"2","status":"refused","code":"CONNECTOR_STOP_REQUIRED"}`: {Done: &tunnelsvc.Done{
			Job:  2,
			End:  "refused",
			Code: "CONNECTOR_STOP_REQUIRED",
		}},
		`"done":{"job":"3","status":"failed","code":"CONNECTOR_DOCTOR_FAILED"}`: {Done: &tunnelsvc.Done{
			Job:  3,
			End:  "failed",
			Code: "CONNECTOR_DOCTOR_FAILED",
		}},
		`"done":{"job":"4","status":"unknown"}`: {Done: &tunnelsvc.Done{
			Job: 4,
			End: "unknown",
		}},
		`"report":{"source":"connector-tunnel","event":"exit","code":"CONNECTOR_TUNNEL_EXIT","state":"observed","phase":"active","runtimeGeneration":"generation","exitCode":7,"forced":false}`: {
			Report: &tunnel.Report{
				Source:            tunnel.ClientSource,
				Event:             "exit",
				Code:              "CONNECTOR_TUNNEL_EXIT",
				Phase:             tunnel.Active,
				RuntimeGeneration: "generation",
				ExitCode:          &code,
			}},
		`"report":{"source":"connector-anchor","event":"cleanup-unknown","code":"CONNECTOR_STOP_UNCONFIRMED","state":"outcome_unknown","phase":"closing","runtimeGeneration":"generation","signal":"SIGKILL","forced":true}`: {
			Report: &tunnel.Report{
				Source:            tunnel.AnchorSource,
				Event:             "cleanup-unknown",
				Code:              "CONNECTOR_STOP_UNCONFIRMED",
				Unknown:           true,
				Phase:             tunnel.Closing,
				RuntimeGeneration: "generation",
				Signal:            "SIGKILL",
				Forced:            true,
			}},
	} {
		answers(t, call(t, &recorder{observed: seen}, observe, `{"next":true}`), `{`+still+`,`+want+`}`)
	}
}

// A message holds only valid text.
func TestTextOfAProcessIsMadeValid(t *testing.T) {
	bad := "a\xffb"
	seen := tunnelsvc.ObserveTunnelResult{Done: &tunnelsvc.Done{
		Job:    1,
		End:    "ok",
		Probed: tunnel.Probed{Version: bad},
	}}
	answers(t, call(t, &recorder{observed: seen}, observe, `{"next":true}`), `{`+still+`,"done":{"job":"1","status":"ok","version":"a�b"}}`)
}
