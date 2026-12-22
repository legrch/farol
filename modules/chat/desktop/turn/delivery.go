package turn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"unicode/utf8"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

var (
	errIssueUnavailable = errors.New("chat_caller_issue_unavailable")
	errIssueInvalid     = errors.New("chat_caller_issue_invalid")
	errIssueCrossed     = errors.New("chat_caller_issue_crossed")
	errIssueGap         = errors.New("chat_caller_issue_gap")
	errIssueBound       = errors.New("chat_caller_issue_bound")
)

// The table binds one actual-owner issuance to exact encoded bytes. Neither
// reading Events nor a successful socket write can mint this ticket or
// acknowledge it.
func (s *Caller) issue(ctx context.Context, token wire.ChatCallerHandle) (*wire.ChatCallerDelivery, error) {
	s.mu.Lock()
	record, err := s.current(token)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if !record.claimKnown || record.issueAttempted {
		s.mu.Unlock()
		return nil, errIssueUnavailable
	}
	record.issueAttempted = true
	s.mu.Unlock()
	// Never hold the table mutex across the actual owner gate or any IO.
	issued, err := record.call.IssueDelivery(ctx)
	if err != nil {
		return nil, err
	}
	data, err := s.group(record.correlation, token, issued)
	if err != nil {
		return nil, err
	}
	id, err := desktop.NewID()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	out := &wire.ChatCallerDelivery{IssuanceId: id, Handle: token, FirstSequence: desktop.Decimal(issued.FirstSequence), LastSequence: desktop.Decimal(issued.LastSequence), Data: string(data), DataSHA256: hex.EncodeToString(sum[:]), DataBytes: desktop.Decimal(uint64(len(data)))}
	if desktop.ValidateValue("ChatCallerDelivery", out) != nil {
		return nil, errIssueInvalid
	}
	return out, nil
}

// The issued group must be the one of this ticket, at most 128 contiguous
// frames and 512 KiB once encoded. Anything else publishes nothing.
func (s *Caller) group(correlation conversation.ComputerContext, token wire.ChatCallerHandle, issued *conversation.CallerDelivery) ([]byte, error) {
	if issued == nil || issued.Context != correlation || issued.ProducerOperationID != token.ProducerOperationId || issued.Call.CallID != token.CallId || issued.FirstSequence == 0 || issued.LastSequence < issued.FirstSequence || issued.LastSequence-issued.FirstSequence >= 128 || uint64(len(issued.Frames)) != issued.LastSequence-issued.FirstSequence+1 {
		return nil, errIssueCrossed
	}
	var data []byte
	for n, frame := range issued.Frames {
		if frame.Sequence != issued.FirstSequence+uint64(n) {
			return nil, errIssueGap
		}
		encoded, err := s.encode(frame)
		if err != nil {
			return nil, err
		}
		// A frame with no bytes would leave a hole the receiver's range check
		// cannot see, and invalid UTF-8 would change under JSON after the digest.
		if len(encoded) == 0 || !utf8.Valid(encoded) {
			return nil, errIssueInvalid
		}
		if len(data)+len(encoded) > 512*1024 {
			return nil, errIssueBound
		}
		data = append(data, encoded...)
	}
	return data, nil
}

func (s *Caller) serveIssue(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatCallerHandle
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatCallerHandle", &in) != nil {
		return desktop.InvalidRequest()
	}
	value, err := s.issue(ctx, in)
	if err != nil {
		return nil, err
	}
	out, err := desktop.ShapedResult("ChatCallerDelivery", value, nil)
	if err != nil {
		return nil, err
	}
	return s.bounded(r, out)
}
