package turn

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

var (
	errCallerFrameBound        = errors.New("chat_caller_frame_bound")
	errCallerAlreadySelected   = errors.New("chat_caller_already_selected")
	errCallerBeginUnknown      = errors.New("chat_caller_begin_unknown")
	errCallerHandleCrossed     = errors.New("chat_caller_handle_crossed")
	errCallerDispatchClaimed   = errors.New("chat_caller_dispatch_already_claimed")
	errCallerCardinality       = errors.New("chat_caller_cardinality_invalid")
	errCallerOutputUnavailable = errors.New("chat_caller_output_unavailable")
	errCallerOutputUnknown     = errors.New("chat_caller_output_unknown")
	errCallerOutputInvalid     = errors.New("chat_caller_output_invalid")
	errCallerReturnUnavailable = errors.New("chat_caller_return_unavailable")
)

type callerRecord struct {
	token                                                 wire.ChatCallerHandle
	correlation                                           conversation.ComputerContext
	call                                                  *conversation.CallerToolCall
	claimed, claimKnown, outputAttempted, returnAttempted bool
	receipt                                               *wire.ChatCallerReceipt
	issueAttempted                                        bool
}

// Caller is the ticket table of the chat.caller methods over the handles of one
// Ingress. It retains opaque owner handles only. The existing Chat owner owns
// the external tool round, retained frames and settlement. It never executes a
// caller tool or selects a Computer executor. Body IDs supply correlation only.
// Its lock is its own, and is never held across an owner call, encoding or IO.
type Caller struct {
	mu      sync.Mutex
	chat    *Ingress
	encode  func(conversation.Frame) ([]byte, error)
	records map[string]*callerRecord
	handles map[string]bool
}

// NewCaller builds an empty table. encode renders one retained frame as the
// bytes an issuance delivers; composition chooses it.
func NewCaller(chat *Ingress, encode func(conversation.Frame) ([]byte, error)) *Caller {
	return &Caller{chat: chat, encode: encode, records: make(map[string]*callerRecord), handles: make(map[string]bool)}
}

// Methods is the caller-tool method set.
func (s *Caller) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.caller.issue":  {Handle: s.serveIssue},
		"chat.caller.check":  {Handle: s.serveCheck},
		"chat.caller.begin":  {Handle: s.serveBegin},
		"chat.caller.claim":  {Handle: s.serveClaim},
		"chat.caller.output": {Handle: s.serveOutput},
		"chat.caller.return": {Handle: s.serveReturn},
	}
}

func (s *Caller) serveCheck(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatCallerHandle
	if r.OperationID != "" || desktop.DecodeBody(r, "ChatCallerHandle", &in) != nil {
		return desktop.InvalidRequest()
	}
	return desktop.ShapedResult("Empty", wire.Empty{}, s.check(ctx, in))
}

func (s *Caller) serveBegin(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatCallerBegin
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatCallerBegin", &in) != nil {
		return desktop.InvalidRequest()
	}
	v, e := s.begin(ctx, in)
	return desktop.ShapedResult("ChatCallerHandle", v, e)
}

func (s *Caller) serveClaim(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatCallerHandle
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatCallerHandle", &in) != nil {
		return desktop.InvalidRequest()
	}
	return desktop.ShapedResult("Empty", wire.Empty{}, s.claim(ctx, in))
}

func (s *Caller) serveOutput(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatCallerAccept
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatCallerAccept", &in) != nil {
		return desktop.InvalidRequest()
	}
	v, e := s.output(ctx, in)
	if e != nil {
		return nil, e
	}
	out, e := desktop.ShapedResult("ChatCallerOutput", v, nil)
	if e != nil {
		return nil, e
	}
	return s.bounded(r, out)
}

func (s *Caller) serveReturn(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatCallerReceipt
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatCallerReceipt", &in) != nil {
		return desktop.InvalidRequest()
	}
	return desktop.ShapedResult("Empty", wire.Empty{}, s.returned(ctx, in))
}

// Normalized output or issued frames plus JSON escaping and common framing must
// fit before transport publication; a failed bound never acknowledges its
// recipient and never reopens the spent attempt.
func (s *Caller) bounded(r desktop.Request, out *desktop.Outcome) (*desktop.Outcome, error) {
	operation := r.OperationID
	raw, err := json.Marshal(wire.Response{Jsonrpc: "2.0", Id: &r.RequestID, Result: &wire.Outcome{Status: "ok", RequestId: r.RequestID, Context: s.chat.Peer(), OperationId: &operation, Data: out.Data}})
	if err != nil || len(raw) > ipc.MaxFrameBytes {
		return nil, errCallerFrameBound
	}
	return out, nil
}

func callerScope(s wire.ChatCallerScope) conversation.CallerScope {
	return conversation.CallerScope{SessionID: s.SessionId, ThreadID: s.ThreadId, TurnID: s.TurnId, RootTurnID: s.RootTurnId, Model: s.Model}
}

func callerFunction(c wire.ChatCallerFunction) conversation.CallerFunctionCall {
	return conversation.CallerFunctionCall{ItemID: c.ItemId, CallID: c.CallId, Name: c.Name, Arguments: c.Arguments, Namespace: c.Namespace}
}

func (s *Caller) begin(ctx context.Context, input wire.ChatCallerBegin) (*wire.ChatCallerHandle, error) {
	h, err := s.chat.Get(input.HandleId)
	if err != nil {
		return nil, err
	}
	correlation, err := h.Conversation.ComputerContext(ctx)
	if err != nil {
		return nil, err
	}
	id, err := desktop.NewID()
	if err != nil {
		return nil, err
	}
	token := wire.ChatCallerHandle{TicketId: id, HandleId: input.HandleId, ProducerOperationId: input.ProducerOperationId, CallId: input.Call.CallId, RelayBinding: input.RelayBinding, RequestSHA256: input.RequestSHA256}
	record := &callerRecord{token: token, correlation: *correlation}
	s.mu.Lock()
	if s.handles[input.HandleId] {
		s.mu.Unlock()
		return nil, errCallerAlreadySelected
	}
	// Keep the tombstone even when original publication is unknown. Never adopt
	// a replacement call/token/route on the same handle after that boundary.
	s.handles[input.HandleId] = true
	s.records[id] = record
	s.mu.Unlock()
	call, err := h.Conversation.BeginCallerTool(ctx, conversation.BeginCallerToolRequest{Context: *correlation, Scope: callerScope(input.Scope), ProducerOperationID: input.ProducerOperationId, Call: callerFunction(input.Call)})
	if err != nil {
		return nil, err
	}
	if call == nil {
		return nil, errCallerBeginUnknown
	}
	s.mu.Lock()
	record.call = call
	s.mu.Unlock()
	return &token, nil
}

// Caller holds mu. The whole ticket is compared by value.
func (s *Caller) current(token wire.ChatCallerHandle) (*callerRecord, error) {
	record := s.records[token.TicketId]
	if record == nil || record.call == nil || record.token != token {
		return nil, errCallerHandleCrossed
	}
	return record, nil
}

// This observation grants no write permit and cannot repeat the original claim.
func (s *Caller) check(ctx context.Context, token wire.ChatCallerHandle) error {
	s.mu.Lock()
	record, err := s.current(token)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return record.call.CheckDispatch(ctx)
}

func (s *Caller) claim(ctx context.Context, token wire.ChatCallerHandle) error {
	s.mu.Lock()
	record, err := s.current(token)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if record.claimed {
		s.mu.Unlock()
		return errCallerDispatchClaimed
	}
	record.claimed = true
	s.mu.Unlock()
	if err = record.call.ClaimDispatch(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	record.claimKnown = true
	s.mu.Unlock()
	return nil
}

func (s *Caller) output(ctx context.Context, input wire.ChatCallerAccept) (*wire.ChatCallerOutput, error) {
	if len(input.Calls) != 1 || len(input.Outputs) != 1 {
		return nil, errCallerCardinality
	}
	s.mu.Lock()
	record, err := s.current(input.Handle)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if !record.claimKnown || record.outputAttempted {
		s.mu.Unlock()
		return nil, errCallerOutputUnavailable
	}
	record.outputAttempted = true
	s.mu.Unlock()
	out, err := record.call.AcceptOutput(ctx, conversation.AcceptCallerOutputRequest{Context: record.correlation, Scope: callerScope(input.Scope), Calls: []conversation.CallerFunctionCall{callerFunction(input.Calls[0])}, Outputs: []conversation.CallerFunctionOutput{{CallID: input.Outputs[0].CallId, Raw: append([]byte(nil), input.Outputs[0].Raw...)}}})
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errCallerOutputUnknown
	}
	receiptID, err := desktop.NewID()
	if err != nil {
		return nil, err
	}
	receipt := wire.ChatCallerReceipt{ReceiptId: receiptID, Handle: record.token, OutputSHA256: out.SHA256, OutputBytes: desktop.Decimal(out.Bytes)}
	result := &wire.ChatCallerOutput{Receipt: receipt, Output: out.Output}
	if desktop.ValidateValue("ChatCallerOutput", result) != nil {
		return nil, errCallerOutputInvalid
	}
	s.mu.Lock()
	record.receipt = &receipt
	s.mu.Unlock()
	return result, nil
}

func (s *Caller) returned(ctx context.Context, receipt wire.ChatCallerReceipt) error {
	s.mu.Lock()
	record, err := s.current(receipt.Handle)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if record.receipt == nil || *record.receipt != receipt || record.returnAttempted {
		s.mu.Unlock()
		return errCallerReturnUnavailable
	}
	record.returnAttempted = true
	s.mu.Unlock()
	return record.call.AcknowledgeReturn(ctx, &conversation.CallerReturn{Context: record.correlation, ProducerOperationID: record.token.ProducerOperationId, CallID: record.token.CallId, OutputSHA256: receipt.OutputSHA256, OutputBytes: desktop.Uint(receipt.OutputBytes), Returned: true})
}
