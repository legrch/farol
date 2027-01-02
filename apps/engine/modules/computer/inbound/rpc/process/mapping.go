package process

import (
	"encoding/base64"
	"encoding/json"
	"strconv"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func execution(in *computerv1.ConnectorExecution) identity.Execution {
	return identity.Execution{
		OwnerID:       in.GetOwnerId(),
		SessionID:     in.GetSessionId(),
		TaskID:        in.GetTaskId(),
		TaskEpoch:     in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(),
		TurnID:        in.GetTurnId(),
		Generation:    in.GetGeneration(),
	}
}

func executionMessage(held identity.Execution) *computerv1.ConnectorExecution {
	return &computerv1.ConnectorExecution{
		OwnerId:       held.OwnerID,
		SessionId:     held.SessionID,
		TaskId:        held.TaskID,
		TaskEpoch:     held.TaskEpoch,
		ParticipantId: held.ParticipantID,
		TurnId:        held.TurnID,
		Generation:    held.Generation,
	}
}

// offset is one canonical decimal output offset within the exact integer range.
func offset(value string) (uint64, bool) {
	n, err := strconv.ParseUint(value, 10, 64)
	return n, err == nil && strconv.FormatUint(n, 10) == value && n <= process.MaximumPosition
}

func mustOffset(value string) uint64 {
	n, _ := offset(value)
	return n
}

// ProcessResult is one read's answer under the slot's current execution. The
// wire's offsets and totals count the bytes the output dropped too. A
// window that does not match the request, or a value outside the wire's bounds, is
// an unknown outcome. Whether the facts allow the state is the service's answer.
func ProcessResult(current identity.Execution, in *computerv1.ConnectorProcessRead, out *process.Reading) (*computerv1.ConnectorProcessResult, error) {
	invalid := func() (*computerv1.ConnectorProcessResult, error) { return nil, unknown() }
	if out == nil {
		return invalid()
	}
	o := out.Observation
	stdoutOffset, stderrOffset := o.StdoutDropped+o.StdoutOffset, o.StderrDropped+o.StderrOffset
	stdoutNext, stderrNext := o.StdoutDropped+o.StdoutNext, o.StderrDropped+o.StderrNext
	stdoutBytes, stderrBytes := o.StdoutDropped+o.StdoutBytes, o.StderrDropped+o.StderrBytes
	if o.Handle != in.GetHandle() || o.StdoutDropped > stdoutBytes || o.StderrDropped > stderrBytes ||
		max(stdoutBytes, stderrBytes) > process.MaximumPosition || stdoutBytes-o.StdoutDropped+stderrBytes-o.StderrDropped > process.MaximumOutput || o.ExitSignal < 0 || o.ExitSignal > 128 {
		return invalid()
	}
	page := func(data []byte, cursor string, dropped, offset, next, total uint64) bool {
		if offset != dropped+process.Position(mustOffset(cursor), dropped, total-dropped, in.GetTail()) || in.GetTail() && next != total {
			return false
		}
		return len(data) <= process.WindowBytes && next == offset+uint64(len(data)) && next <= total
	}
	if !page(o.Stdout, in.GetStdoutOffset(), o.StdoutDropped, stdoutOffset, stdoutNext, stdoutBytes) || !page(o.Stderr, in.GetStderrOffset(), o.StderrDropped, stderrOffset, stderrNext, stderrBytes) {
		return invalid()
	}
	result := &computerv1.ConnectorProcessResult{
		Execution:          executionMessage(current),
		CallId:             in.GetCallId(),
		OperationId:        in.GetOperationId(),
		Handle:             in.GetHandle(),
		State:              string(out.State),
		RootState:          string(o.Root),
		RootWaited:         o.Waited,
		ExitSignal:         uint32(o.ExitSignal),
		GroupCleanup:       string(o.GroupCleanup),
		DescendantCleanup:  string(o.DescendantCleanup),
		StdoutBase64:       base64.StdEncoding.EncodeToString(o.Stdout),
		StderrBase64:       base64.StdEncoding.EncodeToString(o.Stderr),
		StdoutOffset:       stdoutOffset,
		StderrOffset:       stderrOffset,
		StdoutNext:         stdoutNext,
		StderrNext:         stderrNext,
		StdoutBytes:        stdoutBytes,
		StderrBytes:        stderrBytes,
		OutputLimitReached: o.OutputLimitReached,
		OutputDrained:      o.OutputDrained,
		CancelRequested:    o.CancelRequested,
		TimedOut:           o.TimedOut,
		AuthorityLost:      o.AuthorityLost,
	}
	if o.StdoutDropped != 0 {
		result.StdoutDropped = &o.StdoutDropped
	}
	if o.StderrDropped != 0 {
		result.StderrDropped = &o.StderrDropped
	}
	if o.Supervisor != "" {
		supervisor := string(o.Supervisor)
		result.SupervisorState = &supervisor
	}
	if o.EndedLeftRunning {
		result.EndedLeftRunning = &o.EndedLeftRunning
	}
	if o.ExitCode != nil {
		if *o.ExitCode < 0 || *o.ExitCode > 255 {
			return invalid()
		}
		code := uint32(*o.ExitCode)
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
