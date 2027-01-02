// Package memoryresults stands in for the disk result store in tests that
// compose a lifecycle.
package memoryresults

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"reflect"
	"sync"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
)

type retained struct {
	receipt repoport.RetainReceipt
	payload []byte
}

// Active refuses to close a store whose lifetime still runs.
const Active resultrepo.Code = "CHAT_RESULT_RETENTION_ACTIVE"

// Store keeps results in memory for one backend lifetime. The operation key is only an index;
// every retained value and known duplicate must match the full TurnBinding.
// It never evicts, acknowledges, persists or reconstructs admission authority.
// Its receipts name a well formed publication under the root it was given, but
// nothing is on a disk: only tests compose it.
type Store struct {
	mu        sync.Mutex
	lifetime  context.Context
	root      journal.Root
	scope     journal.Scope
	limits    resultrepo.Limits
	entries   map[string]retained
	usedBytes int
	fenced    bool
	closed    bool
}

var _ repoport.DurableResults = (*Store)(nil)

// New refuses an ended lifetime, an unqualified root or scope and limits above
// the product's.
func New(lifetime context.Context, root journal.Root, scope journal.Scope, limits resultrepo.Limits) (*Store, error) {
	if nilContext(lifetime) || lifetime.Err() != nil || root.Device == 0 || root.Inode == 0 || memoryRoot(root).Inode == 0 || !opaque.Valid(scope.ProfileID) || !opaque.Valid(scope.BackendGeneration) ||
		limits.Results < 1 || limits.Results > resultrepo.MaxResults || limits.ResultBytes < 1 || limits.ResultBytes > resultrepo.MaxResultBytes ||
		limits.TotalBytes < limits.ResultBytes || limits.TotalBytes > resultrepo.MaxTotalBytes {
		return nil, resultrepo.Invalid
	}
	return &Store{
		lifetime: lifetime,
		root:     root,
		scope:    scope,
		limits:   limits,
		entries:  make(map[string]retained),
	}, nil
}

// publication attests the request by its own bytes, so that every distinct
// content has a distinct digest.
func publication(root journal.Root, request repoport.RetainResultParams) (journal.ResultPublication, error) {
	below := memoryRoot(root)
	raw, err := json.Marshal(struct {
		Root        journal.Root
		StorageRoot journal.Root
		Request     repoport.RetainResultParams
	}{root, below, request})
	if err != nil || len(raw) > journal.MaxResultRecordBytes {
		return journal.ResultPublication{}, resultrepo.Invalid
	}
	return journal.ResultPublication{
		Version:      1,
		Root:         root,
		StorageRoot:  below,
		Digest:       sha256.Sum256(raw),
		EncodedBytes: uint32(len(raw)),
	}, nil
}

// memoryRoot stands for the directory a disk store would own below its root.
func memoryRoot(root journal.Root) journal.Root {
	root.Inode ^= 1 << 63
	return root
}

// RetainResult copies real bytes before attesting them. An exact known duplicate reads
// the existing receipt, including at capacity; any changed binding/result/bytes
// conflicts without overwriting it. An error authorizes no lifecycle retry.
func (m *Store) RetainResult(ctx context.Context, request repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	if m == nil || nilContext(ctx) {
		return nil, resultrepo.Invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.available(ctx); err != nil {
		return nil, err
	}
	if len(request.Payload) > m.limits.ResultBytes || !request.Binding.Valid() || !request.Result.Valid() || !request.Conversation.Valid(request.Result, request.Payload) {
		return nil, resultrepo.Invalid
	}
	if request.Binding.ProfileID != m.scope.ProfileID || request.Binding.BackendGeneration != m.scope.BackendGeneration {
		return nil, resultrepo.Mismatch
	}
	if old, found := m.entries[request.Binding.OperationID]; found {
		if old.receipt.Binding != request.Binding || old.receipt.Result != request.Result || old.receipt.Conversation != request.Conversation || !bytes.Equal(old.payload, request.Payload) {
			return nil, resultrepo.Conflict
		}
		receipt := old.receipt
		return &receipt, nil
	}
	if len(m.entries) >= m.limits.Results || len(request.Payload) > m.limits.TotalBytes-m.usedBytes {
		return nil, resultrepo.Capacity
	}
	payload := append([]byte(nil), request.Payload...)
	if ctx.Err() != nil || m.lifetime.Err() != nil {
		return nil, resultrepo.Unavailable
	}
	request.Payload = payload
	published, err := publication(m.root, request)
	if err != nil {
		return nil, err
	}
	receipt := repoport.RetainReceipt{
		Binding:      request.Binding,
		Result:       request.Result,
		Conversation: request.Conversation,
		Bytes:        len(payload),
		Publication:  published,
	}
	m.entries[request.Binding.OperationID] = retained{
		receipt: receipt,
		payload: payload,
	}
	m.usedBytes += len(payload)
	return &receipt, nil
}

// ReadResult answers one exact original publication with independent bytes.
func (m *Store) ReadResult(ctx context.Context, q repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	if m == nil || nilContext(ctx) {
		return nil, resultrepo.Invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.available(ctx); err != nil {
		return nil, err
	}
	held, found := m.entries[q.Binding.OperationID]
	if !found || held.receipt.Binding != q.Binding || held.receipt.Result != q.Result || held.receipt.Publication != q.Publication {
		return nil, resultrepo.Mismatch
	}
	return &repoport.RetainResultParams{
		Binding:      q.Binding,
		Result:       q.Result,
		Payload:      append([]byte(nil), held.payload...),
		Conversation: held.receipt.Conversation,
	}, nil
}

// FenceResults makes every later call refuse with the unknown outcome.
func (m *Store) FenceResults(ctx context.Context) error {
	if m == nil || nilContext(ctx) {
		return resultrepo.Invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fenced = true
	return nil
}

// The caller holds the store's mutex.
func (m *Store) available(ctx context.Context) error {
	if m.fenced {
		return &resultrepo.Failure{
			Code:           resultrepo.Unknown,
			OutcomeUnknown: true,
		}
	}
	if m.lifetime == nil || m.closed || m.lifetime.Err() != nil || ctx.Err() != nil {
		return resultrepo.Unavailable
	}
	return nil
}

// Close drops only this store's RAM references after its lifetime has ended.
// Root calls it after stopping the owner; it is not ACK, secure erasure, clean
// retirement evidence or permission to replace a retained journal claim.
func (m *Store) Close() error {
	if m == nil {
		return resultrepo.Invalid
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
