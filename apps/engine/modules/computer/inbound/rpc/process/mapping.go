package process

import (
	"encoding/base64"
	"encoding/json"
	"strconv"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func execution(in *computerv1.ConnectorExecution) domain.Execution {
	return domain.Execution{OwnerID: in.GetOwnerId(), SessionID: in.GetSessionId(), TaskID: in.GetTaskId(), TaskEpoch: in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(), TurnID: in.GetTurnId(), Generation: in.GetGeneration()}
}

func executionMessage(held domain.Execution) *computerv1.ConnectorExecution {
	return &computerv1.ConnectorExecution{OwnerId: held.OwnerID, SessionId: held.SessionID, TaskId: held.TaskID, TaskEpoch: held.TaskEpoch,
		ParticipantId: held.ParticipantID, TurnId: held.TurnID, Generation: held.Generation}
}

// offset is one canonical decimal output offset within the output limit.
func offset(value string) (uint64, bool) {
	n, err := strconv.ParseUint(value, 10, 64)
	return n, err == nil && strconv.FormatUint(n, 10) == value && n <= service.MaximumOutput
}
func mustOffset(value string) uint64 { n, _ := offset(value); return n }

// ProcessResult is one read's answer under the slot's current execution. A
// window that does not match the request, or facts that contradict each other,
// are an unknown outcome.
func ProcessResult(current domain.Execution, in *computerv1.ConnectorProcessRead, out *processct.ReadResponse) (*computerv1.ConnectorProcessResult, error) {
	invalid := func() (*computerv1.ConnectorProcessResult, error) { return nil, unknown() }
	if out == nil || out.Handle != in.GetHandle() || out.StdoutOffset != mustOffset(in.GetStdoutOffset()) || out.StderrOffset != mustOffset(in.GetStderrOffset()) ||
		out.StdoutBytes > service.MaximumOutput || out.StderrBytes > service.MaximumOutput || out.StdoutBytes+out.StderrBytes > service.MaximumOutput || out.ExitSignal < 0 || out.ExitSignal > 128 {
		return invalid()
	}
	page := func(encoded string, offset, next, total uint64) bool {
		bytes, err := base64.StdEncoding.Strict().DecodeString(encoded)
		return err == nil && base64.StdEncoding.EncodeToString(bytes) == encoded && len(bytes) <= service.WindowBytes && next == offset+uint64(len(bytes)) && next <= total
	}
	if !page(out.StdoutBase64, out.StdoutOffset, out.StdoutNext, out.StdoutBytes) || !page(out.StderrBase64, out.StderrOffset, out.StderrNext, out.StderrBytes) {
		return invalid()
	}
	result := &computerv1.ConnectorProcessResult{Execution: executionMessage(current), CallId: in.GetCallId(), OperationId: in.GetOperationId(), Handle: in.GetHandle(),
		State: string(out.State), RootState: string(out.RootState), RootWaited: out.RootWaited, ExitSignal: uint32(out.ExitSignal),
		GroupCleanup: string(out.GroupCleanup), DescendantCleanup: string(out.DescendantCleanup),
		StdoutBase64: out.StdoutBase64, StderrBase64: out.StderrBase64, StdoutOffset: out.StdoutOffset, StderrOffset: out.StderrOffset,
		StdoutNext: out.StdoutNext, StderrNext: out.StderrNext, StdoutBytes: out.StdoutBytes, StderrBytes: out.StderrBytes,
		OutputLimitReached: out.OutputLimitReached, OutputDrained: out.OutputDrained, CancelRequested: out.CancelRequested, TimedOut: out.TimedOut, AuthorityLost: out.AuthorityLost}
	if out.Supervisor != "" {
		supervisor := string(out.Supervisor)
		result.SupervisorState = &supervisor
	}
	if out.EndedLeftRunning {
		result.EndedLeftRunning = &out.EndedLeftRunning
	}
	if out.Supervisor == processct.SupervisorExited && (out.RootState != processct.RootExited || !out.RootWaited || !out.OutputDrained) {
		return invalid()
	}
	if out.State != processct.Unknown && out.Supervisor == processct.SupervisorUnknown {
		return invalid()
	}
	// Root exit can precede the original supervisor Wait. Preserve that live
	// observation without promoting its independent, unverified cleanup facts.
	supervisorPending := out.RootState == processct.RootExited && out.Supervisor == processct.SupervisorRunning
	if out.State == processct.Running && !supervisorPending && (out.GroupCleanup == processct.CleanupUnverified || out.DescendantCleanup == processct.CleanupUnverified) {
		return invalid()
	}
	if out.ExitCode != nil {
		if *out.ExitCode < 0 || *out.ExitCode > 255 {
			return invalid()
		}
		code := uint32(*out.ExitCode)
		result.ExitCode = &code
	}
	if out.RootState == processct.RootRunning {
		if out.RootWaited || out.ExitCode != nil || out.ExitSignal != 0 || out.GroupCleanup == processct.CleanupConfirmed || out.DescendantCleanup == processct.CleanupConfirmed || (out.State == processct.Terminal || out.State == processct.Exited) {
			return invalid()
		}
	} else if out.RootState == processct.RootExited {
		if !out.RootWaited || (out.ExitCode == nil) == (out.ExitSignal == 0) || out.GroupCleanup == processct.CleanupPending || out.DescendantCleanup == processct.CleanupPending || (out.State == processct.Running && !supervisorPending) {
			return invalid()
		}
	}
	if out.State == processct.Terminal && (out.Supervisor == processct.SupervisorRunning || out.GroupCleanup != processct.CleanupConfirmed || out.DescendantCleanup != processct.CleanupConfirmed || !out.OutputDrained) {
		return invalid()
	}
	if out.State == processct.Exited && (out.RootState != processct.RootExited || out.Supervisor != processct.SupervisorExited || !out.OutputDrained ||
		(out.GroupCleanup != processct.CleanupUnverified && out.DescendantCleanup != processct.CleanupUnverified)) {
		return invalid()
	}
	// The answer is admitted as it will be spelled.
	data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(result)
	if err == nil {
		data, err = json.Marshal(json.RawMessage(data))
	}
	if err != nil || wire.Validate("ComputerConnectorProcessResult", data) != nil {
		return invalid()
	}
	return result, nil
}
