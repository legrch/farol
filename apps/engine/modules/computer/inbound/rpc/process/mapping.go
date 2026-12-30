package process

import (
	"encoding/base64"
	"encoding/json"
	"strconv"

	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func execution(in *computerv1.ConnectorExecution) connectorwire.Execution {
	return connectorwire.Execution{OwnerID: in.GetOwnerId(), SessionID: in.GetSessionId(), TaskID: in.GetTaskId(), TaskEpoch: in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(), TurnID: in.GetTurnId(), Generation: in.GetGeneration()}
}

func executionMessage(held connectorwire.Execution) *computerv1.ConnectorExecution {
	return &computerv1.ConnectorExecution{OwnerId: held.OwnerID, SessionId: held.SessionID, TaskId: held.TaskID, TaskEpoch: held.TaskEpoch,
		ParticipantId: held.ParticipantID, TurnId: held.TurnID, Generation: held.Generation}
}

// offset is one canonical decimal output offset within the exact integer range.
func offset(value string) (uint64, bool) {
	n, err := strconv.ParseUint(value, 10, 64)
	return n, err == nil && strconv.FormatUint(n, 10) == value && n <= domain.MaximumPosition
}
func mustOffset(value string) uint64 { n, _ := offset(value); return n }

// ProcessResult is one read's answer under the slot's current execution. A
// window that does not match the request, or a value outside the wire's bounds, is
// an unknown outcome. Whether the facts allow the state is the service's answer.
func ProcessResult(current connectorwire.Execution, in *computerv1.ConnectorProcessRead, out *processct.ReadResponse) (*computerv1.ConnectorProcessResult, error) {
	invalid := func() (*computerv1.ConnectorProcessResult, error) { return nil, unknown() }
	if out == nil || out.Handle != in.GetHandle() || out.StdoutDropped > out.StdoutBytes || out.StderrDropped > out.StderrBytes ||
		max(out.StdoutBytes, out.StderrBytes) > domain.MaximumPosition || out.StdoutBytes-out.StdoutDropped+out.StderrBytes-out.StderrDropped > domain.MaximumOutput || out.ExitSignal < 0 || out.ExitSignal > 128 {
		return invalid()
	}
	page := func(encoded, cursor string, dropped, offset, next, total uint64) bool {
		if offset != dropped+domain.Position(mustOffset(cursor), dropped, total-dropped, in.GetTail()) || in.GetTail() && next != total {
			return false
		}
		bytes, err := base64.StdEncoding.Strict().DecodeString(encoded)
		return err == nil && base64.StdEncoding.EncodeToString(bytes) == encoded && len(bytes) <= domain.WindowBytes && next == offset+uint64(len(bytes)) && next <= total
	}
	if !page(out.StdoutBase64, in.GetStdoutOffset(), out.StdoutDropped, out.StdoutOffset, out.StdoutNext, out.StdoutBytes) || !page(out.StderrBase64, in.GetStderrOffset(), out.StderrDropped, out.StderrOffset, out.StderrNext, out.StderrBytes) {
		return invalid()
	}
	result := &computerv1.ConnectorProcessResult{Execution: executionMessage(current), CallId: in.GetCallId(), OperationId: in.GetOperationId(), Handle: in.GetHandle(),
		State: string(out.State), RootState: string(out.RootState), RootWaited: out.RootWaited, ExitSignal: uint32(out.ExitSignal),
		GroupCleanup: string(out.GroupCleanup), DescendantCleanup: string(out.DescendantCleanup),
		StdoutBase64: out.StdoutBase64, StderrBase64: out.StderrBase64, StdoutOffset: out.StdoutOffset, StderrOffset: out.StderrOffset,
		StdoutNext: out.StdoutNext, StderrNext: out.StderrNext, StdoutBytes: out.StdoutBytes, StderrBytes: out.StderrBytes,
		OutputLimitReached: out.OutputLimitReached, OutputDrained: out.OutputDrained, CancelRequested: out.CancelRequested, TimedOut: out.TimedOut, AuthorityLost: out.AuthorityLost}
	if out.StdoutDropped != 0 {
		result.StdoutDropped = &out.StdoutDropped
	}
	if out.StderrDropped != 0 {
		result.StderrDropped = &out.StderrDropped
	}
	if out.Supervisor != "" {
		supervisor := string(out.Supervisor)
		result.SupervisorState = &supervisor
	}
	if out.EndedLeftRunning {
		result.EndedLeftRunning = &out.EndedLeftRunning
	}
	if out.ExitCode != nil {
		if *out.ExitCode < 0 || *out.ExitCode > 255 {
			return invalid()
		}
		code := uint32(*out.ExitCode)
		result.ExitCode = &code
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
