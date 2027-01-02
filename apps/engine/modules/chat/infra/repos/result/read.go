package result

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// ReadResult matches one exact original publication. It grants no historical terminal
// qualification or current read authority; both belong to the caller service.
func (n *Repo) ReadResult(ctx context.Context, q repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	if n == nil {
		return nil, Invalid
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.check(ctx); err != nil {
		return nil, err
	}
	if !q.Binding.Valid() || !q.Result.Valid() || !q.Publication.Valid() {
		return nil, Invalid
	}
	if q.Binding.ProfileID != n.root.ProfileID || q.Publication.Root != n.root.Identity || q.Publication.StorageRoot != n.disk.identity() {
		return nil, Mismatch
	}
	records, _, err := n.scan(ctx)
	if err != nil {
		return nil, err
	}
	r, found := records[resultKey(repoport.RetainResultParams{Binding: q.Binding})]
	if !found {
		return nil, n.uncertain()
	}
	raw, _ := encodeResult(r)
	if r.Request.Binding != q.Binding || r.Request.Result != q.Result || resultPublication(r, raw) != q.Publication {
		return nil, Mismatch
	}
	copy := r.Request
	copy.Payload = append([]byte(nil), copy.Payload...)
	if ctx.Err() != nil || n.lifetime.Err() != nil {
		return nil, n.uncertain()
	}
	return &copy, nil
}
