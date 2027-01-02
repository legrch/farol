package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestAdmissionAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "admit", func(t *testing.T, input struct {
		Settings settingsRow  `json:"settings"`
		Gate     startGateRow `json:"gate"`
	}) any {
		settings := input.Settings.value()
		err := AdmitStart(settings, input.Gate.gate())
		if err == nil {
			err = AdmitLaunch(settings)
		}
		return refused(t, err)
	})
}

func TestWithheldAccessAdmitsNoStart(t *testing.T) {
	gate := StartGate{
		OriginalStopClear: true,
		Fence:             &FenceRecovery{Status: "reconciled"},
		Withheld:          true,
	}
	for _, repair := range []bool{false, true} {
		gate.Repair, gate.Running = repair, repair
		if err := AdmitStart(Settings{}, gate); err != error(domain.ErrConnectorWithheld) {
			t.Error(repair, err)
		}
	}
	// What may still run is told first.
	gate.Unresolved = true
	if err := AdmitStart(Settings{}, gate); err != error(domain.ErrConnectorUnknown) {
		t.Error(err)
	}
}

func TestAdmitLaunchRefusesAnUncertainConnectorByItself(t *testing.T) {
	// The start asks AdmitStart first; a repair asks this one again later.
	if err := AdmitLaunch(Settings{Connect: Readiness{OutcomeUnknown: true}}); err != error(domain.ErrConnectorUnknown) {
		t.Fatal(err)
	}
}

func TestClassifyStartAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "fault", func(t *testing.T, input struct {
		Settings settingsRow   `json:"settings"`
		Fault    startFaultRow `json:"fault"`
	}) any {
		return startOutcomeRow(ClassifyStart(StartFault(input.Fault)))
	})
}

func TestAnUnclassifiedStartEndsUnknown(t *testing.T) {
	want := StartOutcome{
		Runtime: RuntimeUnknown,
		Refusal: domain.ErrConnectorUnknown,
	}
	for _, fault := range []StartFault{{}, {Stage: "later"}, {Stage: StageObserved}, {
		Stage:    StageObserved,
		Observed: "later",
	}} {
		if got := ClassifyStart(fault); got != want {
			t.Errorf("%+v: %+v", fault, got)
		}
	}
}

// Whatever else a step reported, an effect it says may have happened stays
// unknown.
func TestAnExplicitUnknownOutranksEveryKnownEnd(t *testing.T) {
	want := StartOutcome{
		Runtime: RuntimeUnknown,
		Refusal: domain.ErrConnectorUnknown,
	}
	for _, fault := range []StartFault{
		{Stage: StageOpen},
		{Stage: StageOpen, Classified: true},
		{Stage: StageOpen, Code: "COMPUTER_MCP_GO_LAUNCH_UNAVAILABLE"},
		{Stage: StageOpen, Code: "SECURE_MCP_WORKSPACE_REQUIRED"},
		{Stage: StageOpen, Code: "SECURE_MCP_WORKSPACE_LIMIT"},
		{Stage: StageConfigure},
		{Stage: StageConfigure, Code: string(domain.ErrConnectorConfigure)},
		{Stage: StageDoctor},
		{Stage: StageDoctor, Classified: true, Observed: RuntimeReady},
		{Stage: StageLaunch},
		{Stage: StageLaunch, Observed: RuntimeReady},
		{Stage: StageObserved, Observed: RuntimeReady},
		{Stage: StageObserved, Observed: RuntimeUnreachable},
		// Withdrawal belongs to the launch; elsewhere it excuses nothing.
		{Stage: StageDoctor, Withdrawn: true},
		{Stage: StageObserved, Observed: RuntimeReady, Withdrawn: true},
	} {
		fault.Unknown = true
		if got := ClassifyStart(fault); got != want {
			t.Errorf("%+v: %+v", fault, got)
		}
	}
	// A withdrawn launch publishes nothing: the owner's Stop decides closure.
	withdrawn := StartFault{
		Stage:     StageLaunch,
		Withdrawn: true,
		Unknown:   true,
	}
	if got := ClassifyStart(withdrawn); got != (StartOutcome{Refusal: domain.ErrConnectorStart}) {
		t.Errorf("withdrawn: %+v", got)
	}
}

func TestGenerationsAndIntentKeepTheDesktopBytes(t *testing.T) {
	answers(t, "attempt", func(t *testing.T, input attemptRow) any {
		return map[string]any{"generation": Attempt(input).Generation()}
	})
	answers(t, "lostOpen", func(t *testing.T, input struct {
		RequestID   string `json:"requestId"`
		OperationID string `json:"operationId"`
	}) any {
		return map[string]any{"generation": LostOpenGeneration(input.RequestID, input.OperationID)}
	})
	answers(t, "intent", func(t *testing.T, input spelling) any {
		digest, err := Intent(input).Digest()
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{"digest": digest}
	})
}

func TestOnlyAnUnreachableRuntimeOfADrainIsOwed(t *testing.T) {
	drained, other := drainedForVerification, "TUNNEL_CLIENT_EXECUTABLE_UNSAFE"
	for name, test := range map[string]struct {
		runtime *Runtime
		reason  *string
		owed    bool
	}{
		"drained":       {&Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeUnreachable}}, &drained, true},
		"ready":         {&Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeReady}}, &drained, false},
		"other reason":  {&Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeUnreachable}}, &other, false},
		"no reason":     {&Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeUnreachable}}, nil, false},
		"no runtime":    {nil, &drained, false},
		"unknown state": {&Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeUnknown}}, &drained, false},
	} {
		settings := Settings{
			Connector: Connector{Runtime: test.runtime},
			Connect:   Readiness{Unavailable: test.reason},
		}
		if Drained(settings) != test.owed {
			t.Error(name)
		}
	}
}

func TestAnOpensEndKeepsWhatItKnew(t *testing.T) {
	failed := &domain.OpenError{
		Code:    "connector_open_unconfirmed",
		Unknown: true,
	}
	outcome := ClassifyStart(FaultOf(failed))
	if outcome.Runtime != RuntimeUnknown || failed.Error() != "connector open: connector_open_unconfirmed" {
		t.Fatal(outcome, failed.Error())
	}
}

func TestOnlyAFenceThatHoldsCallsBackAdmits(t *testing.T) {
	for name, row := range map[string]struct {
		fence   *FenceRecovery
		refuses bool
	}{
		"nothing concluded": {nil, true},
		"untouched":         {&FenceRecovery{Status: "untouched"}, false},
		"reconciled":        {&FenceRecovery{Status: "reconciled"}, false},
		"kept, store unread": {&FenceRecovery{
			Status: "kept",
			Code:   "CONTEXT_STORE_UNREADABLE",
		}, false},
		"kept, sentinel up": {&FenceRecovery{
			Status: "kept",
			Code:   "EXECUTION_FENCE_UNRECONCILED",
			Held:   true,
		}, false},
		"kept, nothing raised": {&FenceRecovery{
			Status: "kept",
			Code:   "EXECUTION_FENCE_UNRECONCILED",
		}, true},
	} {
		if row.fence.Refuses() != row.refuses {
			t.Error(name)
		}
	}
}

// The digest is over the intent's spelled bytes, HTML characters escaped.
func TestTheDigestOfAnIntentStays(t *testing.T) {
	for _, row := range []struct {
		intent Intent
		want   string
	}{
		{
			Intent{
				BuildID:             "build <1>&",
				RuntimeID:           "runtime \u2028",
				ComputerGeneration:  7,
				ConnectorGeneration: 9,
			},
			"2ca89b34c239f1f5f2b3b1141d223bb65b50b18d0f3fd402e1f8faa52d00c305",
		},
		{
			Intent{},
			"34e8faecb69f58032cd105a5ee43969c9db611effb66c070c2a3ef24193003fe",
		},
	} {
		if got, err := row.intent.Digest(); err != nil || got != row.want {
			t.Errorf("%+v digests to %s, want %s (%v)", row.intent, got, row.want, err)
		}
	}
}
