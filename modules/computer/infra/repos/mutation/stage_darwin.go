//go:build darwin

package mutation

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// swap is the swap path of one pass, steps S1 to S5 of doc 39. Before the
// swap's rename returns, any error, cancellation or delta overflow deletes the
// run directory and the store is untouched. After it returns, no path but S5
// may delete the run directory.
func (p *retainer) swap(ctx context.Context, set *retainSet, plan retentionPlan, rep *RetainReport) (err error) {
	// A group that expires needs a verified audit entry first. When the log
	// cannot take it, only those groups wait; settled groups still go.
	if plan, err = p.expire(set, plan, rep); err != nil {
		return err
	}
	p.opt.fault("audit")
	if len(plan.groups) == 0 {
		return nil
	}
	deleted := map[string]bool{}
	var expired, gone []string
	expiredGroups := 0
	for _, g := range plan.groups {
		for _, key := range g.keys {
			deleted[key] = true
			gone = append(gone, key)
		}
		if g.expire {
			expired = append(expired, g.keys...)
			expiredGroups++
		}
	}
	retained := make([]string, 0, len(set.names)-len(gone))
	for _, name := range set.names {
		if !deleted[name] {
			retained = append(retained, name)
		}
	}
	slices.Sort(gone)
	slices.Sort(expired)
	cls, err := ensureDir(p.ret, retainClass, p.uid, p.device)
	if err != nil {
		return unavailable()
	}
	defer unix.Close(cls)
	id, err := descriptor.Name("run-", 6, "")
	if err != nil {
		return unavailable()
	}
	if err = unix.Mkdirat(cls, id, 0700); err != nil {
		return unavailable()
	}
	swapped := false
	defer func() {
		if !swapped {
			// Fail-open: until the rename returns the original is the truth,
			// and the whole run directory is only a stage.
			_ = removeTree(context.WithoutCancel(ctx), cls, id, 3)
		}
	}()
	run, err := openPrivateDir(cls, id, p.uid, p.device)
	if err != nil {
		return unavailable()
	}
	defer unix.Close(run)
	if err = unix.Mkdirat(run, "tree", 0700); err != nil {
		return unavailable()
	}
	tree, err := openPrivateDir(run, "tree", p.uid, p.device)
	if err != nil {
		return unavailable()
	}
	defer unix.Close(tree)
	original, err := descriptor.Stat(p.d.dir)
	if err != nil {
		return unavailable()
	}
	stage, err := descriptor.Stat(tree)
	if err != nil {
		return unavailable()
	}
	// S1: the plan is published whole before anything can swap.
	raw, err := encodeRetainPlan(retainPlanFile{Version: 1, Class: retainClass, Original: inodeOf(original), Stage: inodeOf(stage), Deleted: gone, Expired: orEmpty(expired)})
	if err != nil || writeFileAt(run, "plan.json", raw) != nil || unix.Fsync(cls) != nil {
		return unavailable()
	}
	p.opt.fault("s1")
	// S2: clone every retained record, keep its mtime, check each clone. No
	// per-file flush; one flush follows in the window.
	for _, name := range retained {
		if ctx.Err() != nil {
			return errRetainAbort
		}
		if err = cloneFile(p.d.dir, name, tree, set.snap[name], p.uid); err != nil {
			if errors.Is(err, errNoClone) {
				return errNoClone
			}
			return errRetainAbort
		}
		p.opt.fault("clone")
	}
	if err = p.backup(ctx, set, plan, rep); err != nil {
		return err
	}
	p.opt.fault("backup")
	// S3: qualify the stage with the unchanged qualifier, outside the mutex, and
	// require every surviving record to be byte-identical to what S0 read.
	if err = p.verifyTree(ctx, tree, retained, set); err != nil {
		return err
	}
	p.opt.fault("verified")
	// The writer-mutex window: close the delta, flush once, swap, reopen.
	p.r.mu.Lock()
	opened := time.Now()
	swapped, err = p.closeAndSwap(ctx, set, deleted, tree, run, cls, original, stage, opened)
	rep.Window = time.Since(opened)
	p.r.mu.Unlock()
	if !swapped {
		if err == nil {
			err = errRetainAbort
		}
		return err
	}
	if err != nil {
		// Swapped, but this writer is fenced: the next start retires the old tree.
		return err
	}
	rep.Groups, rep.Records, rep.Expired, rep.Retained = len(plan.groups), len(gone), expiredGroups, len(retained)
	for _, key := range gone {
		p.passBytes += set.snap[key].Size
		delete(set.snap, key)
		delete(set.infos, key)
	}
	p.opt.fault("post-swap")
	// S4's flush, then S5: unlink the old tree child first and the run
	// directory last, never before the flush.
	p.backupVerify()
	if ferr := p.finishSwap(ctx, cls, id, run, "post-flush"); ferr != nil {
		// The store is already the verified smaller one; the old tree and the run
		// directory stay and recovery retires them at the next start.
		rep.Err = "RETENTION_RETIRE_PENDING"
	}
	return nil
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// closeAndSwap runs inside the writer mutex: it lists the store again, clones
// only what was written since the first listing (at most 64, else the pass
// aborts), re-validates the whole graph in memory, flushes once and swaps. It
// reports whether the stage tree is now the store.
func (p *retainer) closeAndSwap(ctx context.Context, set *retainSet, deleted map[string]bool, tree, run, cls int, original, stage unix.Stat_t, opened time.Time) (swapped bool, err error) {
	if err = p.r.ready(ctx); err != nil {
		return false, err
	}
	p.opt.hold()
	live, err := p.listLocked(opened)
	if err != nil {
		return false, err
	}
	var add []string
	for name, s := range live {
		old, had := set.snap[name]
		if had && sameFile(old, s) {
			continue
		}
		if deleted[name] {
			return false, errRetainAbort
		}
		add = append(add, name)
	}
	for name := range set.snap {
		if _, ok := live[name]; !ok {
			return false, errRetainAbort
		}
	}
	if len(add) > retainDelta {
		return false, errRetainAbort
	}
	slices.Sort(add)
	exists := func(name string) bool { _, ok := live[name]; return ok }
	for _, name := range add {
		s := live[name]
		if !p.recordOK(name, s) {
			return false, errRetainAbort
		}
		raw, rerr := p.readRecord(p.d.dir, name, s)
		if rerr != nil {
			return false, rerr
		}
		rec, cerr := classifyRetained(p.opt.Selection, name, raw, exists)
		if cerr != nil {
			return false, errRetainAbort
		}
		if _, had := set.snap[name]; had {
			if uerr := unix.Unlinkat(tree, name, 0); uerr != nil {
				return false, errRetainAbort
			}
		}
		if cerr = cloneFile(p.d.dir, name, tree, s, p.uid); cerr != nil {
			return false, errRetainAbort
		}
		if p.over(opened) {
			return false, errRetainAbort
		}
		// The clone must hold exactly the bytes just read.
		var cs unix.Stat_t
		if unix.Fstatat(tree, name, &cs, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return false, errRetainAbort
		}
		if got, rerr := p.readRecord(tree, name, cs); rerr != nil || sha256.Sum256(got) != sha256.Sum256(raw) {
			return false, errRetainAbort
		}
		set.snap[name] = s
		set.infos[name] = retainInfo{retainRecord: rec, sum: sha256.Sum256(raw)}
	}
	if !closedUnder(set, live, deleted) || p.over(opened) {
		return false, errRetainAbort
	}
	p.opt.fault("delta")
	// One flush before the swap covers the plan, the clones, the backup and the
	// audit. The directories carry their own entries.
	if err = errors.Join(fullSync(tree), unix.Fsync(run), unix.Fsync(cls)); err != nil {
		return false, errRetainAbort
	}
	p.opt.fault("pre-swap")
	if p.over(opened) {
		return false, errRetainAbort
	}
	renameErr := p.rename(run)
	if renameErr != nil {
		// The rename's result is not known from its error: a failure can follow
		// the exchange. Only the inode now named mutations says which tree is the
		// store, and it is asked more than once.
		switch p.liveTree(original, stage) {
		case treeOriginal:
			if errors.Is(renameErr, unix.ENOTSUP) || errors.Is(renameErr, unix.EINVAL) || errors.Is(renameErr, unix.ENOSYS) {
				// The volume clones but cannot exchange: only the unlink path runs.
				return false, errNoClone
			}
			return false, errRetainAbort
		case treeStage:
			// The exchange happened; carry on as if the call had returned.
		default:
			// Unknown: both trees stay as they are, this writer can no longer say
			// which one it has pinned, and the next start resolves it read-only.
			p.r.fenced = true
			return true, errSwapUnknown
		}
	}
	if err = p.d.reopenMutations(); err != nil {
		// The swapped store cannot be pinned again: fence this writer.
		p.r.fenced = true
		return true, unavailable()
	}
	return true, nil
}

// over reports whether the writer-mutex window has used its time budget.
func (p *retainer) over(opened time.Time) bool {
	budget := retainWindow
	if p.opt.window > 0 {
		budget = p.opt.window
	}
	return time.Since(opened) > budget
}

// errSwapUnknown is a swap whose outcome could not be read back. It fences the
// writer and keeps the run directory; recovery settles it at the next start.
var errSwapUnknown = errors.New("retention: the swap outcome is unknown")

type liveTreeState uint8

const (
	treeUnknown liveTreeState = iota
	treeOriginal
	treeStage
)

// rename exchanges the stage tree with the live store.
func (p *retainer) rename(run int) error {
	if p.opt.rename != nil {
		return p.opt.rename(p.computer, run)
	}
	return unix.RenameatxNp(p.computer, "mutations", run, "tree", unix.RENAME_SWAP)
}

// liveTree reads which tree is named mutations by inode, retrying a failed read
// before it gives up.
func (p *retainer) liveTree(original, stage unix.Stat_t) liveTreeState {
	for try := 0; try < 5; try++ {
		var cur unix.Stat_t
		if (p.opt.probeFails == nil || !p.opt.probeFails()) && unix.Fstatat(p.computer, "mutations", &cur, unix.AT_SYMLINK_NOFOLLOW) == nil {
			switch inodeOf(cur) {
			case inodeOf(stage):
				return treeStage
			case inodeOf(original):
				return treeOriginal
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return treeUnknown
}

// closedUnder reports whether the records in the listing form a closed set
// under the deletion: every record's links exist, and a record and the records
// it links are all deleted or all kept. This is the delta close.
func closedUnder(set *retainSet, live map[string]unix.Stat_t, deleted map[string]bool) bool {
	for name := range live {
		info, ok := set.infos[name]
		if !ok {
			return false
		}
		for _, link := range info.links {
			if _, ok := live[link]; !ok || deleted[link] != deleted[name] {
				return false
			}
		}
	}
	return true
}

// verifyTree is S3: the stage must hold exactly the retained names, every one a
// private regular file, and the unchanged fresh qualifier must accept the whole
// set. It runs outside the writer mutex.
func (p *retainer) verifyTree(ctx context.Context, tree int, retained []string, set *retainSet) error {
	names, err := readNames(tree)
	if err != nil {
		return errRetainAbort
	}
	slices.Sort(names)
	if !slices.Equal(names, retained) {
		return errRetainAbort
	}
	q, err := newHistoryQualifier(ctx, p.opt.Selection)
	if err != nil {
		return errRetainAbort
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return errRetainAbort
		}
		var s unix.Stat_t
		if unix.Fstatat(tree, name, &s, unix.AT_SYMLINK_NOFOLLOW) != nil || !p.recordOK(name, s) {
			return errRetainAbort
		}
		raw, err := p.readRecord(tree, name, s)
		if err != nil {
			return err
		}
		// A record that survives must be the very bytes S0 read, not merely
		// bytes the qualifier accepts.
		if info, ok := set.infos[name]; !ok || sha256.Sum256(raw) != info.sum {
			return errRetainAbort
		}
		if q.add(name, raw) != nil {
			return errRetainAbort
		}
	}
	if _, err := q.finish(); err != nil {
		return errRetainAbort
	}
	return nil
}
