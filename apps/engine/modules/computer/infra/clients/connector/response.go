package connector

import (
	"encoding/json"
	"io"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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
			case io.ErrUnexpectedEOF:
				code = codeTruncated
			case ipc.ErrFrame:
				code = codeViolation
			}
			s.end(failure.New(failure.Unknown, code))
			return
		}
		if err := s.deliver(raw); err != nil {
			s.end(err)
			return
		}
	}
}

// deliver gives one answer to its request. An answer that no request of this
// connection can have is why the connection ends, in the Node adapter's codes.
func (s *session) deliver(raw []byte) error {
	broken := func(code string) error { return failure.New(failure.Unknown, code) }
	response, code := decode(raw)
	if code != "" {
		return broken(code)
	}
	if response.Id == nil {
		return broken(codeCrossedID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.pending[*response.Id]
	if !ok {
		return broken(codeCrossedID)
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
			return broken(codeCrossed)
		}
		got.answer = clientport.MemberAnswer{
			Status:              result.Status,
			Code:                value(result.Code),
			RefusalReason:       value(result.RefusalReason),
			NativeRefusalReason: value(result.NativeRefusalReason),
			Data:                result.Data,
		}
		s.unresolved = s.unresolved || entry.operationID != "" && uncertain(result)
	} else {
		// The server faults a request before any owner runs. A fault names no
		// operation, so an effect cannot be shown to be that one.
		if entry.operationID != "" {
			return broken(codeUncorrelated)
		}
		got.err = failure.New(failure.Refused, codeProtocol)
	}
	delete(s.pending, *response.Id)
	close(s.changed)
	s.changed = make(chan struct{})
	entry.settle(got)
	return nil
}

// correlates reports an answer that names its request and this backend.
func (s *session) correlates(result *wire.Outcome, id, operationID string) bool {
	return result.RequestId == id && value(result.OperationId) == operationID && (result.OperationId == nil) == (operationID == "") &&
		result.Context.ProfileId == s.binding.ProfileId && result.Context.BackendGeneration == s.binding.BackendGeneration
}

// decode admits one response of the closed wire, else it says why not.
func decode(raw []byte) (wire.Response, string) {
	var response wire.Response
	if ipc.ValidateJSON(raw) != nil {
		return response, codeViolation
	}
	raw = unclassified(raw)
	if wire.Validate("Response", raw) != nil || json.Unmarshal(raw, &response) != nil {
		return response, codeResponse
	}
	return response, ""
}

// unclassified gives a natively refused command whose reason is missing, or is
// none that the wire knows, the reason "unclassified": the reason only
// diagnoses, and is no cause to lose the answer and the connection with it.
// Nothing else is changed.
func unclassified(raw []byte) []byte {
	var whole, result map[string]json.RawMessage
	var status, code string
	if json.Unmarshal(raw, &whole) != nil || json.Unmarshal(whole["result"], &result) != nil ||
		json.Unmarshal(result["status"], &status) != nil || status != "refused" ||
		json.Unmarshal(result["code"], &code) != nil || code != "PROCESS_NATIVE_REFUSED" {
		return raw
	}
	if _, given := result["nativeRefusalReason"]; given && wire.Validate("Response", raw) == nil {
		return raw
	}
	result["nativeRefusalReason"] = json.RawMessage(`"unclassified"`)
	changed, err := compact(result)
	if err == nil {
		whole["result"] = changed
		changed, err = compact(whole)
	}
	if err != nil {
		return raw
	}
	return changed
}

// uncertain reports an answer that leaves the effect's outcome open.
func uncertain(result *wire.Outcome) bool {
	var data struct {
		Phase any `json:"phase"`
	}
	return result.Status == "unknown" || json.Unmarshal(result.Data, &data) == nil && data.Phase == "outcome_unknown"
}
