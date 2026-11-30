//go:build darwin

package mutation

import (
	"context"
	"crypto/sha256"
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
	var err error
	// A group that expires needs a verified audit entry first; when the log
	// cannot take it, only those groups wait.
	if plan, err = p.expire(set, plan, rep); err != nil {
		return err
	}
	p.opt.fault("audit")
	if len(plan.groups) == 0 {
		return nil
	}
	deleted := map[string]bool{}
	for _, g := range plan.groups {
		for _, key := range g.keys {
			deleted[key] = true
		}
	}
	// Backup is durable before the first unlink.
	if err := p.backup(ctx, set, plan, rep); err != nil {
		return err
	}
	p.opt.fault("backup")
	if err := fullSync(p.ret); err != nil {
		return errRetainAbort
	}
	p.opt.fault("pre-unlink")
	started := false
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
		window, removed, err := p.unlinkBatch(ctx, set, deleted, batch)
		rep.Window = max(rep.Window, window)
		// Count exactly what left the store, even when the batch then failed.
		gone := map[string]bool{}
		for _, key := range removed {
			gone[key] = true
			rep.Records++
			p.passBytes += set.snap[key].Size
			delete(set.snap, key)
			delete(set.infos, key)
			delete(deleted, key)
		}
		for _, g := range batch {
			if complete(g.keys, gone) {
				rep.Groups++
				if g.expire {
					rep.Expired++
				}
			}
		}
		if len(removed) > 0 && !started {
			started = true
			p.backupVerify()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// complete reports whether every key is in gone.
func complete(keys []string, gone map[string]bool) bool {
	for _, key := range keys {
		if !gone[key] {
			return false
		}
	}
	return true
}

// unlinkBatch removes whole groups under the writer mutex and returns the keys
// that actually left the store, also on failure. It reads the names again first
// (names only, not every stat, to keep the window short): a name that vanished,
// a new record that links into a group about to go, or a member that changed stops
// the pass before anything of this batch is touched. The window's time budget is
// enforced: past it, nothing more is unlinked.
func (p *retainer) unlinkBatch(ctx context.Context, set *retainSet, deleted map[string]bool, batch []retentionGroup) (window time.Duration, removed []string, err error) {
	p.r.mu.Lock()
	defer p.r.mu.Unlock()
	opened := time.Now()
	defer func() { window = time.Since(opened) }()
	if err := p.r.ready(ctx); err != nil {
		return 0, nil, err
	}
	p.opt.hold()
	if p.d.check() != nil {
		return 0, nil, unavailable()
	}
	names, rerr := readNames(p.d.dir)
	if rerr != nil || len(names) > p.opt.names {
		return 0, nil, errRetainAbort
	}
	live := make(map[string]unix.Stat_t, len(names))
	var added []string
	have := make(map[string]bool, len(names))
	for _, name := range names {
		have[name] = true
		if _, known := set.snap[name]; !known {
			added = append(added, name)
		}
	}
	for name := range set.snap {
		if !have[name] {
			return 0, nil, errRetainAbort
		}
	}
	if len(added) > retainDelta {
		return 0, nil, errRetainAbort
	}
	slices.Sort(added)
	// Stat only what matters: this batch's members and the new names.
	statOf := func(name string) (unix.Stat_t, error) {
		var s unix.Stat_t
		if unix.Fstatat(p.d.dir, name, &s, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return s, errRetainAbort
		}
		return s, nil
	}
	for _, g := range batch {
		for _, key := range g.keys {
			s, err := statOf(key)
			if err != nil || !sameFile(set.snap[key], s) {
				return 0, nil, errRetainAbort
			}
		}
	}
	exists := func(name string) bool { return have[name] }
	for _, name := range added {
		s, err := statOf(name)
		if err != nil || !p.recordOK(name, s) {
			return 0, nil, errRetainAbort
		}
		live[name] = s
		raw, err := p.readRecord(p.d.dir, name, s)
		if err != nil {
			return 0, nil, err
		}
		rec, err := classifyRetained(p.opt.Selection, name, raw, exists)
		if err != nil {
			return 0, nil, errRetainAbort
		}
		set.snap[name] = s
		set.infos[name] = retainInfo{retainRecord: rec, sum: sha256.Sum256(raw)}
	}
	// The graph, with the names now present: no live record may link across the
	// deletion (a deleted key and a kept one) or to a missing key.
	for name := range have {
		info, ok := set.infos[name]
		if !ok {
			return 0, nil, errRetainAbort
		}
		for _, link := range info.links {
			if !have[link] || deleted[link] != deleted[name] {
				return 0, nil, errRetainAbort
			}
		}
	}
	for _, g := range batch {
		keys := slices.Clone(g.keys)
		// Children first: a cleanup child or a marker before its parent.
		slices.SortStableFunc(keys, func(a, b string) int { return rank(set.infos[a]) - rank(set.infos[b]) })
		for _, key := range keys {
			if p.over(opened) {
				return 0, removed, errRetainAbort
			}
			if err := unix.Unlinkat(p.d.dir, key, 0); err != nil {
				// A partial group is a store every build still accepts; its
				// remaining members form a smaller group the next pass takes.
				return 0, removed, errRetainAbort
			}
			removed = append(removed, key)
			p.opt.fault("unlink")
		}
	}
	if err := unix.Fsync(p.d.dir); err != nil {
		return 0, removed, errRetainAbort
	}
	return 0, removed, nil
}

func rank(i retainInfo) int {
	if i.kind == retainChild {
		return 0
	}
	return 1
}
