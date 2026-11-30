//go:build darwin

package mutation

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// unlink is the unlink path: the store is above the measured capacity or the
// volume does not clone, so groups leave one record at a time, children before
// their parents. Every intermediate state is a store every build accepts. Output
// groups never reach it; they wait for the swap. The cost is proportional to the
// batch, and the writer mutex is held for at most 64 files at a time.
func (p *retainer) unlink(ctx context.Context, set *retainSet, plan retentionPlan, rep *RetainReport) error {
	deleted := map[string]bool{}
	for _, g := range plan.groups {
		for _, key := range g.keys {
			deleted[key] = true
		}
		if g.expire {
			rep.Expired++
		}
	}
	// Backup and audit are durable before the first unlink.
	if err := p.backup(ctx, set, plan, rep); err != nil {
		return err
	}
	p.opt.fault("backup")
	if err := p.expire(set, plan); err != nil {
		return err
	}
	p.opt.fault("audit")
	if err := errors.Join(fullSync(p.ret)); err != nil {
		return errRetainAbort
	}
	p.opt.fault("pre-unlink")
	for next := 0; next < len(plan.groups); {
		batch, files := []retentionGroup(nil), 0
		for next < len(plan.groups) && (len(batch) == 0 || files+len(plan.groups[next].keys) <= retainBatch) {
			batch = append(batch, plan.groups[next])
			files += len(plan.groups[next].keys)
			next++
		}
		if ctx.Err() != nil {
			return errRetainAbort
		}
		window, err := p.unlinkBatch(ctx, set, deleted, batch)
		rep.Window = max(rep.Window, window)
		if err != nil {
			return err
		}
		if rep.Groups == 0 {
			p.backupVerify()
		}
		for _, g := range batch {
			rep.Groups++
			rep.Records += len(g.keys)
			for _, key := range g.keys {
				p.passBytes += set.snap[key].Size
				delete(set.snap, key)
				delete(set.infos, key)
				delete(deleted, key)
			}
		}
	}
	return nil
}

// unlinkBatch removes whole groups under the writer mutex. It lists the store
// again first: a record that changed or vanished, or a new record that links into
// a group about to go, stops the pass before anything of this batch is touched.
func (p *retainer) unlinkBatch(ctx context.Context, set *retainSet, deleted map[string]bool, batch []retentionGroup) (time.Duration, error) {
	p.r.mu.Lock()
	defer p.r.mu.Unlock()
	opened := time.Now()
	if err := p.r.ready(ctx); err != nil {
		return 0, err
	}
	p.opt.hold()
	live, err := p.listLocked()
	if err != nil {
		return 0, err
	}
	exists := func(name string) bool { _, ok := live[name]; return ok }
	var added []string
	for name, s := range live {
		old, had := set.snap[name]
		switch {
		case had && sameFile(old, s):
		case had || deleted[name]:
			return 0, errRetainAbort
		default:
			added = append(added, name)
		}
	}
	for name := range set.snap {
		if _, ok := live[name]; !ok {
			return 0, errRetainAbort
		}
	}
	if len(added) > retainDelta {
		return 0, errRetainAbort
	}
	slices.Sort(added)
	for _, name := range added {
		s := live[name]
		if !p.recordOK(name, s) {
			return 0, errRetainAbort
		}
		raw, err := p.readRecord(p.d.dir, name, s)
		if err != nil {
			return 0, err
		}
		rec, err := classifyRetained(p.opt.Selection, name, raw, exists)
		if err != nil {
			return 0, errRetainAbort
		}
		set.snap[name] = s
		set.infos[name] = retainInfo{retainRecord: rec, sum: sha256.Sum256(raw)}
	}
	if !closedUnder(set, live, deleted) {
		return 0, errRetainAbort
	}
	for _, g := range batch {
		keys := slices.Clone(g.keys)
		// Children first: a cleanup child or a marker before its parent.
		slices.SortStableFunc(keys, func(a, b string) int { return rank(set.infos[a]) - rank(set.infos[b]) })
		for _, key := range keys {
			if err := unix.Unlinkat(p.d.dir, key, 0); err != nil {
				// A partial group is a store every build still accepts; its
				// remaining members form a smaller group the next pass takes.
				return time.Since(opened), errRetainAbort
			}
			p.opt.fault("unlink")
		}
	}
	if err := unix.Fsync(p.d.dir); err != nil {
		return time.Since(opened), errRetainAbort
	}
	return time.Since(opened), nil
}

func rank(i retainInfo) int {
	if i.kind == retainChild {
		return 0
	}
	return 1
}
