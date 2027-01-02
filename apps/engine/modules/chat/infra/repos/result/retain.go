package result

import (
	"bytes"
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func (n *Repo) RetainResult(ctx context.Context, q repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	if n == nil {
		return nil, Invalid
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.check(ctx); err != nil {
		return nil, err
	}
	if len(q.Payload) > n.limits.ResultBytes || !q.Binding.Valid() || !q.Result.Valid() || !q.Conversation.Valid(q.Result, q.Payload) {
		return nil, Invalid
	}
	if q.Binding.ProfileID != n.scope.ProfileID || q.Binding.BackendGeneration != n.scope.BackendGeneration {
		return nil, Mismatch
	}
	q.Payload = append([]byte(nil), q.Payload...)
	r := resultRecord{
		Version:     1,
		Root:        n.root.Identity,
		StorageRoot: n.disk.identity(),
		Request:     q,
	}
	raw, err := encodeResult(r)
	if err != nil {
		return nil, err
	}
	records, total, err := n.scan(ctx)
	if err != nil {
		return nil, err
	}
	key := resultKey(q)
	p := resultPublication(r, raw)
	if old, found := records[key]; found {
		oldRaw, _ := encodeResult(old)
		if !bytes.Equal(oldRaw, raw) {
			return nil, Conflict
		}
		if known, ok := n.known[key]; !ok || known != p {
			return nil, n.uncertain()
		}
		if ctx.Err() != nil || n.lifetime.Err() != nil {
			return nil, n.uncertain()
		}
		return resultReceipt(r, p), nil
	}
	if len(records) >= n.limits.Results || len(q.Payload) > n.limits.TotalBytes-total {
		return nil, Capacity
	}
	if ctx.Err() != nil || n.lifetime.Err() != nil {
		return nil, Unavailable
	}
	if n.disk.append(ctx, key, raw) != nil {
		return nil, n.uncertain()
	}
	visible, err := n.disk.read(ctx, key)
	if err != nil || !bytes.Equal(visible, raw) {
		return nil, n.uncertain()
	}
	// Full scan includes durable readback, bounds and unexpected-inventory checks.
	final, _, err := n.scan(ctx)
	if err != nil {
		return nil, err
	}
	committed, present := final[key]
	committedRaw, encodeErr := encodeResult(committed)
	if !present || encodeErr != nil || !bytes.Equal(committedRaw, raw) || ctx.Err() != nil || n.lifetime.Err() != nil {
		return nil, n.uncertain()
	}
	n.known[key] = p
	return resultReceipt(r, p), nil
}

func resultReceipt(r resultRecord, p journal.ResultPublication) *repoport.RetainReceipt {
	return &repoport.RetainReceipt{
		Binding:      r.Request.Binding,
		Result:       r.Request.Result,
		Conversation: r.Request.Conversation,
		Bytes:        len(r.Request.Payload),
		Publication:  p,
	}
}
