// Package result retains bounded delivery bytes outside journal and Activity.
package result

import (
	"context"
	"reflect"
	"sync"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/pkg/profile"
)

type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid     Code = "CHAT_RESULT_RETENTION_INVALID"
	Mismatch    Code = "CHAT_RESULT_RETENTION_MISMATCH"
	Conflict    Code = "CHAT_RESULT_RETENTION_CONFLICT"
	Capacity    Code = "CHAT_RESULT_RETENTION_CAPACITY"
	Unavailable Code = "CHAT_RESULT_RETENTION_UNAVAILABLE"
)

const MaxResults = turn.MaxRequests
const MaxResultBytes = 8192
const MaxTotalBytes = MaxResults * MaxResultBytes

type Limits struct {
	Results     int
	ResultBytes int
	TotalBytes  int
}

func TextLimits() Limits {
	return Limits{
		Results:     MaxResults,
		ResultBytes: MaxResultBytes,
		TotalBytes:  MaxTotalBytes,
	}
}

const (
	Refused Code = "CHAT_RESULT_STORAGE_REFUSED"
	Unknown Code = "CHAT_RESULT_STORAGE_UNKNOWN"
)

// Failure contains classified, content-free storage uncertainty.
type Failure struct {
	Code           Code
	OutcomeUnknown bool
}

func (e *Failure) Error() string {
	return string(e.Code)
}

func (e *Failure) Unwrap() error { return e.Code }

func resultFailure(c Code, unknown bool) error {
	return &Failure{
		Code:           c,
		OutcomeUnknown: unknown,
	}
}

// Root is trusted boot input. Path names the already qualified Chat root.
// The adapter owns only its fixed chat-results child.
type Root struct {
	Path      string
	ProfileID string
	Identity  journal.Root
}

// RootOf maps the chat profile root the start verified to the open result root.
func RootOf(chat profile.Root) Root {
	return Root{
		Path:      chat.Path,
		ProfileID: chat.ProfileID,
		Identity: journal.Root{
			Device:   chat.Device,
			Inode:    chat.Inode,
			OwnerUID: chat.OwnerUID,
		},
	}
}

// RetiredRootOf maps the bound profile root and the chat owner to the root of
// the retired archive, which lives beside the profile rather than in Chat.
func RetiredRootOf(binding profile.Binding, profileID string, owner uint32) Root {
	return Root{
		Path:      binding.Root,
		ProfileID: profileID,
		Identity: journal.Root{
			Device:   binding.Device,
			Inode:    binding.Inode,
			OwnerUID: owner,
		},
	}
}

// resultStorage is private: fixtures exercise codec/publication failure without
// acquiring native roots, filesystem claims, processes or provider authority.
type resultStorage interface {
	identity() journal.Root
	inventory(context.Context) ([]string, error)
	read(context.Context, string) ([]byte, error)
	append(context.Context, string, []byte) error
	poison() error
	close() error
}

// Repo holds one exclusive lifetime claim. Loaded records are historical data;
// only publications known successful in this live owner qualify duplicate Retain.
type Repo struct {
	mu       sync.Mutex
	lifetime context.Context
	root     Root
	scope    journal.Scope
	limits   Limits
	disk     resultStorage
	known    map[string]journal.ResultPublication
	poisoned bool
	closed   bool
	fenceErr error
	closeErr error
}

var _ repoport.DurableResults = (*Repo)(nil)

func validResultComposition(ctx, lifetime context.Context, root Root, scope journal.Scope, limits Limits, mode string) bool {
	return !nilContext(ctx) && !nilContext(lifetime) && ctx.Err() == nil && lifetime.Err() == nil && opaque.Valid(root.ProfileID) && root.ProfileID == scope.ProfileID && opaque.Valid(scope.BackendGeneration) && root.Identity.Device != 0 && root.Identity.Inode != 0 && (mode == "create" || mode == "open") && limits.Results > 0 && limits.Results <= MaxResults && limits.ResultBytes > 0 && limits.ResultBytes <= MaxResultBytes && limits.TotalBytes >= limits.ResultBytes && limits.TotalBytes <= MaxTotalBytes
}
func newResultOwner(ctx, lifetime context.Context, root Root, scope journal.Scope, limits Limits, disk resultStorage) (*Repo, error) {
	n := &Repo{
		lifetime: lifetime,
		root:     root,
		scope:    scope,
		limits:   limits,
		disk:     disk,
		known:    make(map[string]journal.ResultPublication),
	}
	_, _, err := n.scan(ctx)
	if err != nil {
		_ = n.Close()
		return nil, err
	}
	return n, nil
}
func (n *Repo) check(ctx context.Context) error {
	if nilContext(ctx) {
		return Invalid
	}
	if n.poisoned {
		return resultFailure(Unknown, true)
	}
	if n.disk == nil || n.closed || nilContext(n.lifetime) || n.lifetime.Err() != nil || ctx.Err() != nil {
		return Unavailable
	}
	return nil
}
func (n *Repo) uncertain() error {
	if !n.poisoned {
		n.poisoned = true
		n.fenceErr = n.disk.poison()
	}
	return resultFailure(Unknown, true)
}

// scan qualifies all retained bytes, including earlier backend generations.
// Neither a valid commit nor this scan proves the caller saw Retain success.
func (n *Repo) scan(ctx context.Context) (map[string]resultRecord, int, error) {
	keys, err := n.disk.inventory(ctx)
	if err != nil || len(keys) > MaxResults {
		return nil, 0, n.uncertain()
	}
	records := make(map[string]resultRecord, len(keys))
	total := 0
	for _, key := range keys {
		if _, exists := records[key]; exists {
			return nil, 0, n.uncertain()
		}
		raw, err := n.disk.read(ctx, key)
		if err != nil {
			return nil, 0, n.uncertain()
		}
		r, err := decodeResult(raw)
		if err != nil || r.Root != n.root.Identity || r.StorageRoot != n.disk.identity() || r.Request.Binding.ProfileID != n.root.ProfileID || resultKey(r.Request) != key {
			return nil, 0, n.uncertain()
		}
		total += len(r.Request.Payload)
		if total > MaxTotalBytes {
			return nil, 0, n.uncertain()
		}
		records[key] = r
	}
	// Recheck the inventory after IO. A lost/extra file is never an empty store.
	after, err := n.disk.inventory(ctx)
	if err != nil || len(after) != len(records) {
		return nil, 0, n.uncertain()
	}
	seen := make(map[string]bool, len(after))
	for _, key := range after {
		if _, ok := records[key]; !ok || seen[key] {
			return nil, 0, n.uncertain()
		}
		seen[key] = true
	}
	if ctx.Err() != nil || n.lifetime.Err() != nil {
		return nil, 0, n.uncertain()
	}
	// Records that previously returned success must still exist unchanged.
	for key, p := range n.known {
		r, exists := records[key]
		raw, err := encodeResult(r)
		if !exists || err != nil || resultPublication(r, raw) != p {
			return nil, 0, n.uncertain()
		}
	}
	return records, total, nil
}

func (n *Repo) Close() error {
	if n == nil {
		return Invalid
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return n.closeErr
	}
	n.closed = true
	if n.disk != nil && n.disk.close() != nil {
		n.closeErr = resultFailure(Unknown, true)
		n.poisoned = true
	}
	n.known = nil
	return n.closeErr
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
