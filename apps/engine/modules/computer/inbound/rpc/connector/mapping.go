package connector

import (
	"math"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func binding(in *computerv1.ConnectorBinding) connectordomain.Binding {
	return connectordomain.Binding{BuildID: in.GetBuildId(), ProfileID: in.GetProfileId(), BackendGeneration: in.GetBackendGeneration(),
		RuntimeID: in.GetRuntimeId(), ConnectorGeneration: in.GetConnectorGeneration()}
}

// bindingMessage is the binding of a disclosed state. All but the build's name
// are identifiers.
func bindingMessage(held connectordomain.Binding) *computerv1.ConnectorBinding {
	return &computerv1.ConnectorBinding{BuildId: strings.ToValidUTF8(held.BuildID, "\uFFFD"), ProfileId: held.ProfileID, BackendGeneration: held.BackendGeneration,
		RuntimeId: held.RuntimeID, ConnectorGeneration: held.ConnectorGeneration}
}

func executionMessage(held connectordomain.Execution) *computerv1.ConnectorExecution {
	return &computerv1.ConnectorExecution{OwnerId: held.OwnerID, SessionId: held.SessionID, TaskId: held.TaskID, TaskEpoch: held.TaskEpoch,
		ParticipantId: held.ParticipantID, TurnId: held.TurnID, Generation: held.Generation}
}

// state is a disclosed state, whose limits the session has judged.
func state(held connectordomain.VerificationState) *computerv1.ConnectorVerificationState {
	answer := &computerv1.ConnectorVerificationState{Binding: bindingMessage(held.Binding), CheckId: held.CheckID, ReceiptSha256: held.ReceiptSHA256}
	if r := held.Receipt; r != nil {
		answer.Receipt = &computerv1.ConnectorVerificationReceipt{Binding: bindingMessage(r.Binding), Execution: executionMessage(r.Execution),
			ChallengeSha256: r.ChallengeSHA256, WorkspaceId: r.WorkspaceID, CallIdSha256: r.CallIDSHA256, EntryCount: r.EntryCount, Truncated: r.Truncated}
	}
	if r := held.CatalogueReceipt; r != nil {
		answer.CatalogueReceipt = &computerv1.ConnectorCatalogueVerificationReceipt{Binding: bindingMessage(r.Binding), Execution: executionMessage(r.Execution),
			ChallengeSha256: r.ChallengeSHA256, CallIdSha256: r.CallIDSHA256, WorkspaceCount: r.WorkspaceCount}
	}
	return answer
}

// copied is an optional value that no longer shares the message's.
func copied[T any](value *T) *T {
	if value == nil {
		return nil
	}
	held := *value
	return &held
}

func httpStatus(value *uint32) *uint64 {
	if value == nil {
		return nil
	}
	held := uint64(*value)
	return &held
}

// seconds reads the texts of a health read, and keeps that one of them is no
// finite number.
type seconds struct{ failed bool }

func (s *seconds) of(text string) float64 {
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		s.failed = true
	}
	return value
}

// Snapshot is what the desktop read of the client's health, each supplied part of
// it before anything is observed, also a detail that can contribute nothing good.
// One that cannot be told is an invalid request: no part is left out for it.
func Snapshot(in *computerv1.ConnectorHealthSnapshot) (*domain.ConnectionHealthSnapshot, error) {
	if in == nil {
		return nil, nil
	}
	var told seconds
	read := &domain.ConnectionHealthSnapshot{
		SnapshotAtMillis: in.GetSnapshotAtMillis(), RuntimeInstanceID: in.GetRuntimeInstanceId(), RuntimeStartedAtMillis: in.GetRuntimeStartedAtMillis(),
		RuntimeLifecycle: in.GetRuntimeLifecycle(), RuntimeLimited: in.GetRuntimeLimited(), Live: in.GetLive(), Ready: in.GetReady(), Truncated: in.GetTruncated(),
	}
	if poll := in.GetControlPlane(); poll != nil {
		read.ControlPlane = &domain.ControlPlaneHealth{Status: poll.GetStatus(), State: poll.GetState(), Limited: poll.GetLimited(), ObservedAtMillis: copied(poll.ObservedAtMillis)}
		if d := poll.GetDetails(); d != nil {
			read.ControlPlane.Details = &domain.ControlPlaneHealthDetails{
				LastAttemptMillis: copied(d.LastAttemptMillis), LastSuccessMillis: copied(d.LastSuccessMillis),
				LastErrorMillis: copied(d.LastErrorMillis), NextRetryMillis: copied(d.NextRetryMillis),
				ConsecutiveFailures: d.GetConsecutiveFailures(), CurrentPollAgeSeconds: told.of(d.GetCurrentPollAgeSeconds()),
				ConfiguredWaitSeconds: told.of(d.GetConfiguredWaitSeconds()), EffectiveWaitSeconds: told.of(d.GetEffectiveWaitSeconds()),
				DeadlineSeconds: told.of(d.GetDeadlineSeconds()), FailureCategory: copied(d.FailureCategory), HTTPStatus: httpStatus(d.HttpStatus),
			}
		}
	}
	if delivery := in.GetResponseDelivery(); delivery != nil {
		read.ResponseDelivery = &domain.ResponseDeliveryHealth{Status: delivery.GetStatus(), State: delivery.GetState(), Limited: delivery.GetLimited(),
			ObservedAtMillis: copied(delivery.ObservedAtMillis)}
		if d := delivery.GetDetails(); d != nil {
			read.ResponseDelivery.Details = &domain.ResponseDeliveryHealthDetails{
				InProgress: d.GetInProgress(), Attempts: d.GetAttempts(), Retries: d.GetRetries(),
				Accepted: d.GetAccepted(), Completed: d.GetCompleted(), TerminalFailures: d.GetTerminalFailures(),
				LastAcceptedMillis: copied(d.LastAcceptedMillis), LastCompletedMillis: copied(d.LastCompletedMillis), LastFailureMillis: copied(d.LastFailureMillis),
				Disposition: d.GetDisposition(), FailureCategory: copied(d.FailureCategory), HTTPStatus: httpStatus(d.HttpStatus),
			}
		}
	}
	if told.failed {
		return nil, errRequest
	}
	return read, nil
}
