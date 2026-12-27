package connector

import (
	"encoding/json"
	"io"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// receive reads answers until the connection ends.
func (s *session) receive() {
	defer close(s.read)
	for {
		raw, err := ipc.ReadFrame(s.conn)
		if err != nil {
			code := codeTransport
			switch err {
			case io.EOF:
				code = codeEnded
			case ipc.ErrFrame:
				code = codeViolation
			}
			s.end(failure.New(failure.Unknown, code))
			return
		}
		if !s.deliver(raw) {
			s.end(failure.New(failure.Unknown, codeViolation))
			return
		}
	}
}

// deliver gives one answer to its request, false for one that no request of
// this connection can have.
func (s *session) deliver(raw []byte) bool {
	response, ok := decode(raw)
	if !ok || response.Id == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.pending[*response.Id]
	if !ok {
		return false
	}
	for _, other := range s.pending {
		if other.sequence > entry.sequence {
			select {
			case other.heard <- struct{}{}:
			default:
			}
		}
	}
	var got reply
	if result := response.Result; result != nil {
		if !s.correlates(result, *response.Id, entry.operationID) {
			return false
		}
		got.answer = client.MemberAnswer{Status: result.Status, Code: value(result.Code), RefusalReason: value(result.RefusalReason),
			NativeRefusalReason: value(result.NativeRefusalReason), Data: result.Data}
		s.unresolved = s.unresolved || entry.operationID != "" && uncertain(result)
	} else {
		// The server faults a request before any owner runs. A fault names no
		// operation, so an effect cannot be shown to be that one.
		if response.Error == nil || entry.operationID != "" {
			return false
		}
		got.err = failure.New(failure.Refused, codeProtocol)
	}
	delete(s.pending, *response.Id)
	close(s.changed)
	s.changed = make(chan struct{})
	entry.settle(got)
	return true
}

// correlates reports an answer that names its request and this backend.
func (s *session) correlates(result *wire.Outcome, id, operationID string) bool {
	return result.RequestId == id && value(result.OperationId) == operationID && (result.OperationId == nil) == (operationID == "") &&
		result.Context.ProfileId == s.binding.ProfileId && result.Context.BackendGeneration == s.binding.BackendGeneration
}

// decode admits one response of the closed wire.
func decode(raw []byte) (wire.Response, bool) {
	var response wire.Response
	ok := ipc.ValidateJSON(raw) == nil && wire.Validate("Response", raw) == nil && json.Unmarshal(raw, &response) == nil
	return response, ok
}

// uncertain reports an answer that leaves the effect's outcome open.
func uncertain(result *wire.Outcome) bool {
	var data struct {
		Phase any `json:"phase"`
	}
	return result.Status == "unknown" || json.Unmarshal(result.Data, &data) == nil && data.Phase == "outcome_unknown"
}
