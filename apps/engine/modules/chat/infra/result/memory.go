// Package result retains bounded delivery bytes outside journal and Activity.
package result

import (
	"bytes"
	"context"
	"reflect"
	"sync"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid     Code = "CHAT_RESULT_RETENTION_INVALID"
	Mismatch    Code = "CHAT_RESULT_RETENTION_MISMATCH"
	Conflict    Code = "CHAT_RESULT_RETENTION_CONFLICT"
	Capacity    Code = "CHAT_RESULT_RETENTION_CAPACITY"
	Unavailable Code = "CHAT_RESULT_RETENTION_UNAVAILABLE"
	Active      Code = "CHAT_RESULT_RETENTION_ACTIVE"
)

const MaxResults = turn.MaxRequests
const MaxResultBytes = 8192
const MaxTotalBytes = MaxResults * MaxResultBytes

type Limits struct{ Results, ResultBytes, TotalBytes int }

func TextLimits() Limits {
	return Limits{Results: MaxResults, ResultBytes: MaxResultBytes, TotalBytes: MaxTotalBytes}
}

type retained struct {
	receipt store.RetainReceipt
	payload []byte
}

// Memory belongs to one backend lifetime. The operation key is only an index;
// every retained value and known duplicate must match the full TurnBinding.
// It never evicts, acknowledges, persists or reconstructs admission authority.
// Its receipts name a publication under the root it was given, in the bytes a
// disk store would write, but nothing is on a disk: only tests compose it.
type Memory struct {
	mu        sync.Mutex
	lifetime  context.Context
	root      journal.Root
	scope     journal.Scope
	limits    Limits
	entries   map[string]retained
	usedBytes int
	fenced    bool
	closed    bool
}

var _ store.DurableResults = (*Memory)(nil)

func NewMemory(lifetime context.Context, root journal.Root, scope journal.Scope, limits Limits) (*Memory, error) {
	if nilContext(lifetime) || lifetime.Err() != nil || !validRoots(root, memoryRoot(root)) || !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) ||
		limits.Results < 1 || limits.Results > MaxResults || limits.ResultBytes < 1 || limits.ResultBytes > MaxResultBytes ||
		limits.TotalBytes < limits.ResultBytes || limits.TotalBytes > MaxTotalBytes {
		return nil, Invalid
	}
	return &Memory{lifetime: lifetime, root: root, scope: scope, limits: limits, entries: make(map[string]retained)}, nil
}

// memoryRoot stands for the directory a disk store would own below its root.
func memoryRoot(root journal.Root) journal.Root {
	root.Inode ^= 1 << 63
	return root
}

// Retain copies real bytes before attesting them. An exact known duplicate reads
// the existing receipt, including at capacity; any changed binding/result/bytes
// conflicts without overwriting it. An error authorizes no lifecycle retry.
func (m *Memory) Retain(ctx context.Context, request store.RetainRequest) (*store.RetainReceipt, error) {
	if m == nil || nilContext(ctx) {
		return nil, Invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.available(ctx); err != nil {
		return nil, err
	}
	if len(request.Payload) > m.limits.ResultBytes || !validBinding(request.Binding) || !validResult(request.Result) || !request.Conversation.Valid(request.Result, request.Payload) {
		return nil, Invalid
	}
	if request.Binding.ProfileID != m.scope.ProfileID || request.Binding.BackendGeneration != m.scope.BackendGeneration {
		return nil, Mismatch
	}
	if old, found := m.entries[request.Binding.OperationID]; found {
		if old.receipt.Binding != request.Binding || old.receipt.Result != request.Result || old.receipt.Conversation != request.Conversation || !bytes.Equal(old.payload, request.Payload) {
			return nil, Conflict
		}
		receipt := old.receipt
		return &receipt, nil
	}
	if len(m.entries) >= m.limits.Results || len(request.Payload) > m.limits.TotalBytes-m.usedBytes {
		return nil, Capacity
	}
	payload := append([]byte(nil), request.Payload...)
	if ctx.Err() != nil || m.lifetime.Err() != nil {
		return nil, Unavailable
	}
	request.Payload = payload
	record := resultRecord{Version: 1, Root: m.root, StorageRoot: memoryRoot(m.root), Request: request}
	raw, err := encodeResult(record)
	if err != nil {
		return nil, err
	}
	receipt := *resultReceipt(record, resultPublication(record, raw))
	m.entries[request.Binding.OperationID] = retained{receipt: receipt, payload: payload}
	m.usedBytes += len(payload)
	return &receipt, nil
}

// Read answers one exact original publication with independent bytes.
func (m *Memory) Read(ctx context.Context, q store.ResultRead) (*store.RetainRequest, error) {
	if m == nil || nilContext(ctx) {
		return nil, Invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.available(ctx); err != nil {
		return nil, err
	}
	held, found := m.entries[q.Binding.OperationID]
	if !found || held.receipt.Binding != q.Binding || held.receipt.Result != q.Result || held.receipt.Publication != q.Publication {
		return nil, Mismatch
	}
	return &store.RetainRequest{Binding: q.Binding, Result: q.Result, Payload: append([]byte(nil), held.payload...), Conversation: held.receipt.Conversation}, nil
}

// Fence makes every later call refuse with the unknown outcome.
func (m *Memory) Fence(ctx context.Context) error {
	if m == nil || nilContext(ctx) {
		return Invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fenced = true
	return nil
}

// The caller holds the store's mutex.
func (m *Memory) available(ctx context.Context) error {
	if m.fenced {
		return resultFailure(Unknown, true)
	}
	if m.lifetime == nil || m.closed || m.lifetime.Err() != nil || ctx.Err() != nil {
		return Unavailable
	}
	return nil
}

// Close drops only this store's RAM references after its lifetime has ended.
// Root calls it after stopping the owner; it is not ACK, secure erasure, clean
// retirement evidence or permission to replace a retained journal claim.
func (m *Memory) Close() error {
	if m == nil {
		return Invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	if m.lifetime == nil || m.lifetime.Err() == nil {
		return Active
	}
	m.closed = true
	m.entries = nil
	m.usedBytes = 0
	return nil
}

func validBinding(b turn.TurnBinding) bool {
	for _, s := range []string{b.ProfileID, b.BackendGeneration, b.OwnerID, b.SessionID, b.TaskID, b.ParticipantID, b.TurnID, b.OperationID} {
		if !opaque.Valid(s) {
			return false
		}
	}
	return b.TaskEpoch > 0 && b.TurnGeneration > 0
}
func validResult(r turn.Result) bool {
	if !opaque.Valid(r.ID) || len(r.Code) < 1 || len(r.Code) > 120 {
		return false
	}
	for n, ch := range r.Code {
		if ch >= 'A' && ch <= 'Z' {
			continue
		}
		if n > 0 && ((ch >= '0' && ch <= '9') || ch == '_') {
			continue
		}
		return false
	}
	switch r.Outcome {
	case turn.Completed, turn.Refused, turn.Failed, turn.CancelledOutcome, turn.UnknownOutcome:
		return true
	default:
		return false
	}
}
func nilContext(ctx context.Context) bool {
	if ctx == nil {
		return true
	}
	v := reflect.ValueOf(ctx)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}
