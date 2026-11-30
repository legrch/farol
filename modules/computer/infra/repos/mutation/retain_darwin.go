//go:build darwin

package mutation

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// retainer is one lifetime's retention. It borrows the repository's pinned
// descriptors (they stay open until Close has joined it) and owns only the
// retention directory.
type retainer struct {
	r     *Repository
	d     *disk
	opt   RetainOptions
	uid   uint32
	dev   int32
	trust retentionTrust
	// clock is the state this start wrote; its high-water mark is the lowest wall
	// time a later pass may run at.
	clock retentionClock
	// halt ends the lifetime's passes after an outcome that needs the next start.
	halt bool
	// Borrowed from the repository's pins: the state root, go-core and the
	// computer root that holds `mutations` and the writer lock.
	state, gocore, computer int
	// ret is the retention directory beside go-core; owned.
	ret    int
	device int32
	// skip is set when recovery could not make the class safe for this start.
	skip    bool
	reports []RetainReport
	// noClone is set once this volume refused a clone or a swap: output groups
	// stay and only the unlink path runs.
	noClone bool
	// passBytes counts the bytes the current pass removed.
	passBytes int64
}

// Retain starts the asynchronous retention of this repository's history and
// returns at once. It never blocks the start or an IPC call: every step runs
// in one goroutine that takes the writer mutex only for short bounded windows.
// The channel receives one summary when the goroutine ends. Any failure leaves
// the store as it was or as a fully verified smaller store; it never fails the
// caller, and the next pass or start retries.
func (r *Repository) Retain(ctx context.Context, opts RetainOptions) <-chan RetainResult {
	out := make(chan RetainResult, 1)
	refuse := func(gate string) <-chan RetainResult {
		out <- RetainResult{Gate: gate}
		close(out)
		return out
	}
	if r == nil || ctx == nil || ctx.Err() != nil {
		return refuse("unavailable")
	}
	opts = opts.defaulted()
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	p, err := r.newRetainer(opts, cancel, done)
	if err != nil {
		cancel()
		if errors.Is(err, errRetainStarted) {
			return refuse("started")
		}
		return refuse("layout")
	}
	go func() {
		defer close(done)
		defer cancel()
		defer func() { _ = unix.Close(p.ret) }()
		result := p.run(runCtx)
		out <- result
		close(out)
		p.watch(runCtx)
	}()
	return out
}

// errRetainTooLarge means the store has more names than one pass can hold; the
// report says so every pass, and nothing is deleted from a listing that is not whole.
var errRetainTooLarge = errors.New("retention: more names than one pass can list")

// errUnqualified means the unchanged qualifier refuses the live store, so no group
// of it is a deletion candidate.
var errUnqualified = errors.New("retention: the live store does not qualify")

var errRetainStarted = errors.New("retention: already started")

// newRetainer binds the pinned descriptors, opens the retention directory
// beside go-core (creating it private on the first run) and registers the worker,
// all under the repository mutex: Close sets closing under the same mutex before
// it joins, so it either refuses this Retain or joins the registered worker, and
// the borrowed descriptors are never released under a worker that has not
// registered. Only the layout farol-state/go-core/computer is served.
func (r *Repository) newRetainer(opts RetainOptions, cancel context.CancelFunc, done chan struct{}) (*retainer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.closing || r.fenced {
		return nil, unavailable()
	}
	d, ok := r.disk.(*disk)
	if !ok || d.check() != nil {
		return nil, unavailable()
	}
	n := len(d.pins)
	if n < 5 || d.pins[n-1].name != "mutations" || d.pins[n-2].name != "computer" || d.pins[n-3].name != "go-core" {
		return nil, unavailable()
	}
	p := &retainer{r: r, d: d, opt: opts, noClone: opts.noClone, uid: d.root.OwnerUID, state: d.pins[n-4].fd, gocore: d.pins[n-3].fd, computer: d.pins[n-2].fd}
	computer := d.pins[n-2].initial
	p.dev = computer.Dev
	fd, err := ensureDir(p.state, "retention", p.uid, computer.Dev)
	if err != nil {
		return nil, unavailable()
	}
	p.ret, p.device = fd, computer.Dev
	if !r.retain.begin(cancel, done) {
		_ = unix.Close(fd)
		return nil, errRetainStarted
	}
	// From now on every record this lifetime writes is remembered, so a wall clock
	// that is rolled back cannot make fresh replay evidence look old.
	d.track()
	return p, nil
}

func gateName(g retentionGate) string {
	switch g {
	case retentionFirst:
		return "first"
	case retentionBehind:
		return "behind"
	case retentionBirth:
		return "birth"
	}
	return ""
}

// run is the goroutine body: the trusted clock, recovery, housekeeping, then up
// to eight passes a minute apart. It reports every outcome and fails nothing.
func (p *retainer) run(ctx context.Context) (result RetainResult) {
	defer func() { result.Reports = p.reports }()
	if !p.advance() {
		result.Gate = "clock"
		return result
	}
	result.Gate = gateName(p.trust.gate)
	p.recoverRuns(ctx)
	p.housekeeping(ctx)
	if p.skip || ctx.Err() != nil {
		return result
	}
	if !p.sleep(ctx, p.opt.delay) {
		return result
	}
	for n := 1; n <= p.opt.passes; n++ {
		more := p.pass(ctx, n)
		if !more || p.halt || ctx.Err() != nil || n == p.opt.passes || !p.sleep(ctx, p.opt.interval) {
			break
		}
	}
	return result
}

// observeClock reads the wall clock and, when it is below the start's high-water
// mark, writes the rollback window durably (Floor, Mark, closed gate), so a later
// start that finds the clock restored still knows which mtimes cannot be trusted.
// It reports whether the clock is behind.
func (p *retainer) observeClock() bool {
	wall := p.opt.now()
	if !wall.Before(p.clock.Wall) {
		return false
	}
	next := rolledBack(p.clock, wall)
	if next.Floor.Equal(p.clock.Floor) && !p.clock.Open {
		return true
	}
	if raw, err := encodeRetentionClock(next); err == nil && next.valid() && writeFileAt(p.ret, "clock.json", raw) == nil {
		p.clock = next
	}
	return true
}

// watch keeps sampling the clock for the rest of the lifetime, after the passes
// are done, so a rollback that no pass saw is still remembered.
func (p *retainer) watch(ctx context.Context) {
	for p.sleep(ctx, p.opt.interval) {
		p.observeClock()
	}
}

func (p *retainer) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (p *retainer) report(rep RetainReport) {
	p.reports = append(p.reports, rep)
	if w := p.opt.Diagnostics; w != nil {
		// One line, no path and no record content.
		fmt.Fprintf(w, "retention: pass=%d path=%s groups=%d/%d records=%d/%d expired=%d held=%d retained=%d unknown=%t backup=%s err=%s\n",
			rep.Pass, rep.Path, rep.Groups, rep.PlannedGroups, rep.Records, rep.PlannedRecords, rep.Expired, rep.Held, rep.Retained, rep.Unknown, rep.Backup, rep.Err)
	}
	if p.opt.Report != nil {
		p.opt.Report(rep)
	}
}

// advance records this start in retention/clock.json, durably, and fixes the
// trusted time every age of this lifetime is measured against.
func (p *retainer) advance() bool {
	var prev *retentionClock
	if raw, err := readFileAt(p.ret, "clock.json", p.uid, 4096); err == nil {
		prev = decodeRetentionClock(raw)
	}
	var born time.Time
	if p.opt.born != nil {
		if t, ok := p.opt.born(); ok {
			born = t
		}
	} else if s, err := descriptor.Stat(p.gocore); err == nil && s.Btim.Sec > 0 {
		born = time.Unix(s.Btim.Unix())
	}
	next, trust := advanceRetentionClock(prev, p.opt.now(), born)
	raw, err := encodeRetentionClock(next)
	if err != nil || writeFileAt(p.ret, "clock.json", raw) != nil {
		return false
	}
	p.trust, p.clock = trust, next
	return true
}

// housekeeping releases an expired backup, counts this start against its three
// and purges audit segments past their 180 days. Failures are reported and
// never block a pass.
func (p *retainer) housekeeping(ctx context.Context) {
	if err := p.backupTick(ctx); err != nil {
		p.report(RetainReport{Err: "RETENTION_BACKUP_HOUSEKEEPING"})
	}
	if err := p.auditPurge(ctx, p.trust.now); err != nil {
		p.report(RetainReport{Err: "RETENTION_AUDIT_HOUSEKEEPING"})
	}
}

func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return s.Value
		}
	}
	return info.Main.Version
}

// ---- recovery ---------------------------------------------------------

func inodeOf(s unix.Stat_t) retainInode { return retainInode{Dev: uint64(s.Dev), Ino: s.Ino} }

// recoverRuns settles every leftover run directory of the class without
// decoding a record, by the recovery table of doc 39. Before the swap's rename
// returns the original store is the truth; after it the stage tree is.
func (p *retainer) recoverRuns(ctx context.Context) {
	cls, err := openPrivateDir(p.ret, retainClass, p.uid, p.device)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			p.skip = true
			p.report(RetainReport{Err: "RETENTION_RUN_UNREADABLE"})
		}
		return
	}
	defer unix.Close(cls)
	names, err := readNames(cls)
	if err != nil {
		p.skip = true
		p.report(RetainReport{Err: "RETENTION_RUN_UNREADABLE"})
		return
	}
	slices.Sort(names)
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		if !strings.HasPrefix(name, "run-") {
			continue
		}
		switch p.settleRun(ctx, cls, name) {
		case settleDone:
		case settleQuarantine:
			if !p.quarantine(ctx, cls, name) {
				p.skip = true
			}
		default:
			p.skip = true
		}
	}
}

type settled uint8

const (
	settleDone settled = iota
	settleQuarantine
	settleStop
)

func (p *retainer) settleRun(ctx context.Context, cls int, name string) settled {
	run, err := openPrivateDir(cls, name, p.uid, p.device)
	if err != nil {
		return settleQuarantine
	}
	defer unix.Close(run)
	raw, err := readFileAt(run, "plan.json", p.uid, 8<<20)
	if errors.Is(err, unix.ENOENT) {
		// The plan is published before anything can swap: absent means the
		// store was never swapped and the run directory is only a stage.
		if removeTree(ctx, cls, name, 3) != nil {
			return settleStop
		}
		return settleDone
	}
	plan := (*retainPlanFile)(nil)
	if err == nil {
		plan = decodeRetainPlan(raw)
	}
	if plan == nil {
		return settleQuarantine
	}
	var live unix.Stat_t
	if unix.Fstatat(p.computer, "mutations", &live, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return settleStop
	}
	switch inodeOf(live) {
	case plan.Original:
		if removeTree(ctx, cls, name, 3) != nil {
			return settleStop
		}
		return settleDone
	case plan.Stage:
		if p.finishSwap(ctx, cls, name, run, "recover-retire") != nil {
			return settleStop
		}
		return settleDone
	}
	return settleQuarantine
}

// finishSwap is S4's flush and S5 for a run whose swap is already visible:
// flush both parents, then unlink the old tree and the run directory.
func (p *retainer) finishSwap(ctx context.Context, cls int, name string, run int, point string) error {
	if err := errors.Join(fullSync(p.computer), fullSync(run)); err != nil {
		return err
	}
	p.opt.fault(point)
	if err := removeTree(ctx, run, "tree", 2); err != nil {
		return err
	}
	if err := unix.Unlinkat(run, "plan.json", 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	entries, err := readNames(run)
	if err != nil {
		return err
	}
	for _, leftover := range entries {
		// Only this pass's own temp file can remain beside the plan.
		if !strings.HasPrefix(leftover, ".plan.json.tmp-") {
			return unix.ENOTEMPTY
		}
		if err := unix.Unlinkat(run, leftover, 0); err != nil {
			return err
		}
	}
	return unix.Unlinkat(cls, name, unix.AT_REMOVEDIR)
}

// quarantine moves a run directory that cannot be proved either way into the
// one quarantine slot, so nothing is deleted without proof and retention is not
// switched off. An occupied, unexpired slot skips retention for this start.
func (p *retainer) quarantine(ctx context.Context, cls int, name string) bool {
	slot, err := ensureDir(p.ret, "quarantine", p.uid, p.device)
	if err != nil {
		p.report(RetainReport{Err: "RETENTION_QUARANTINE_UNAVAILABLE"})
		return false
	}
	defer unix.Close(slot)
	held, err := readNames(slot)
	if err != nil {
		return false
	}
	for _, other := range held {
		at, err := entryMTime(slot, other)
		if err != nil || p.trust.now.Sub(at) <= quarantineKeep {
			p.report(RetainReport{Err: "RETENTION_QUARANTINE_OCCUPIED"})
			return false
		}
		if removeTree(ctx, slot, other, 3) != nil {
			return false
		}
	}
	if unix.Renameat(cls, name, slot, name) != nil {
		return false
	}
	// Custody starts now, on the retention clock: the slot expires 30 days from
	// here, not from whenever the run directory was last written.
	now := unix.NsecToTimespec(p.trust.now.UnixNano())
	if unix.UtimesNanoAt(slot, name, []unix.Timespec{now, now}, unix.AT_SYMLINK_NOFOLLOW) != nil || fullSync(slot) != nil || unix.Fsync(cls) != nil {
		return false
	}
	p.report(RetainReport{Err: "RETENTION_RUN_QUARANTINED"})
	return true
}

// ---- one pass ---------------------------------------------------------

// retainInfo is what a pass keeps per record: its classification and the digest
// of the exact bytes that were decoded.
type retainInfo struct {
	retainRecord
	sum [32]byte
}

// retainSet is one pass's view of the store: the listing the pass was planned
// on, every record's classification and the planner's members.
type retainSet struct {
	snap    map[string]unix.Stat_t
	infos   map[string]retainInfo
	names   []string
	members []retentionMember
	// idle is set when no record is old enough to prune; nothing was decoded.
	idle bool
}

func (p *retainer) recordOK(name string, s unix.Stat_t) bool {
	return validRetainKey(name) && descriptor.Private(s, unix.S_IFREG, 0600, p.uid) && s.Size >= 1 && s.Size <= maxRecordBytes
}

// listLocked stats every name of the live directory. When opened is set the
// caller holds the repository mutex and the listing stops with errRetainAbort once
// the window's time budget is spent; with a zero opened it runs outside the
// mutex and the caller checks the names it needs to be records.
func (p *retainer) listLocked(opened time.Time) (map[string]unix.Stat_t, error) {
	if p.d.check() != nil {
		return nil, unavailable()
	}
	names, err := readNames(p.d.dir)
	if err != nil {
		return nil, errRetainAbort
	}
	if len(names) > p.opt.names {
		return nil, errRetainTooLarge
	}
	out := make(map[string]unix.Stat_t, len(names))
	for n, name := range names {
		if !opened.IsZero() && n%256 == 0 && p.over(opened) {
			return nil, errRetainAbort
		}
		var s unix.Stat_t
		if unix.Fstatat(p.d.dir, name, &s, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return nil, errRetainAbort
		}
		out[name] = s
	}
	return out, nil
}

// snapshot lists the store outside the writer mutex. A name that is not a record
// is retried a few times, because a writer's stage file exists only between its
// creation and its link; one that stays is a real leftover and aborts the plan.
func (p *retainer) snapshot(ctx context.Context) (map[string]unix.Stat_t, error) {
	var snap map[string]unix.Stat_t
	for try := 0; try < 4; try++ {
		var err error
		if snap, err = p.listLocked(time.Time{}); err != nil {
			return nil, err
		}
		transient := false
		for name, s := range snap {
			if !p.recordOK(name, s) {
				transient = true
				break
			}
		}
		if !transient || !p.sleep(ctx, 20*time.Millisecond) {
			break
		}
	}
	return snap, nil
}

// readRecord reads one live record and requires it to be exactly the file the
// listing saw, before and after the read.
func (p *retainer) readRecord(dir int, name string, want unix.Stat_t) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errRetainAbort
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	before, err := descriptor.Stat(fd)
	if err != nil || !sameFile(want, before) {
		return nil, errRetainAbort
	}
	raw, err := limit.Read(f, maxRecordBytes)
	after, statErr := descriptor.Stat(fd)
	if err != nil || statErr != nil || !sameFile(before, after) || int64(len(raw)) != before.Size {
		return nil, errRetainAbort
	}
	return raw, nil
}

// load lists the live store under the mutex, then decodes every record outside
// it. Every record is decoded, not only the old ones: a young file-cleanup child
// binds an old file mutation, and only decoding it shows the link.
func (p *retainer) load(ctx context.Context) (*retainSet, error) {
	// The listing runs outside the writer mutex; only the readiness check and
	// the copy of the written-key set, taken after it, hold it.
	p.r.mu.Lock()
	err := p.r.ready(ctx)
	p.r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	snap, err := p.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	p.r.mu.Lock()
	touched, touchedFull := maps.Clone(p.d.written), p.d.writtenFull
	p.r.mu.Unlock()
	if touchedFull {
		return nil, errRetainAbort
	}
	set := &retainSet{snap: snap, infos: make(map[string]retainInfo, len(snap))}
	for name := range snap {
		set.names = append(set.names, name)
	}
	slices.Sort(set.names)
	old := false
	for _, name := range set.names {
		s := snap[name]
		if p.recordOK(name, s) && p.trust.age(time.Unix(s.Mtim.Unix())) > p.opt.policy.settled {
			old = true
		}
	}
	if !old || p.trust.gate != retentionOpen {
		set.idle = true
		return set, nil
	}
	exists := func(name string) bool { _, ok := snap[name]; return ok }
	// The unchanged qualifier sees every record before the planner does: a chunk
	// whose payload digest is wrong, an unclaimed chunk or any other record the
	// builds refuse makes the whole pass abort, never a deletion candidate.
	q, err := newHistoryQualifier(ctx, p.opt.Selection)
	if err != nil {
		return nil, errUnqualified
	}
	for n, name := range set.names {
		if n%64 == 0 && ctx.Err() != nil {
			return nil, errRetainAbort
		}
		s := snap[name]
		m := retentionMember{key: name, size: s.Size, mtime: time.Unix(s.Mtim.Unix())}
		if _, fresh := touched[name]; fresh {
			// Written in this lifetime: its mtime may come from a wall clock that
			// was rolled back, so it is as young as anything can be.
			m.mtime = p.trust.now
		}
		if !p.recordOK(name, s) {
			m.foreign = true
			set.members = append(set.members, m)
			continue
		}
		raw, err := p.readRecord(p.d.dir, name, s)
		if err != nil {
			return nil, err
		}
		if q.add(name, raw) != nil {
			return nil, errUnqualified
		}
		rec, err := classifyRetained(p.opt.Selection, name, raw, exists)
		if err != nil {
			m.foreign = true
			set.members = append(set.members, m)
			continue
		}
		m.protected, m.links = rec.protected, rec.links
		set.infos[name] = retainInfo{retainRecord: rec, sum: sha256.Sum256(raw)}
		set.members = append(set.members, m)
	}
	if _, err := q.finish(); err != nil {
		return nil, errUnqualified
	}
	return set, nil
}

// groupSwapOnly reports whether any member of the group is an output terminal or
// chunk, which no child-first order can remove.
func (set *retainSet) groupSwapOnly(g retentionGroup) bool {
	for _, key := range g.keys {
		if set.infos[key].kind.swapOnly() {
			return true
		}
	}
	return false
}

// planUnlink plans for the unlink path: the groups only a verified copy can drop
// are held back, whole, and the planner is asked again until its selection holds
// none. Membership stays closed under links, so every intermediate state of a
// child-first removal is accepted by every build. The pass was already triggered
// by the full plan, so the trigger thresholds are not asked again of the smaller
// one; held counts the groups left for a swap.
func (p *retainer) planUnlink(set *retainSet) (plan retentionPlan, held int, err error) {
	members := slices.Clone(set.members)
	policy := p.opt.policy
	policy.groups = 1
	for {
		plan, err = planRetention(policy, p.trust, members)
		if err != nil || !plan.pass {
			return plan, held, err
		}
		drop := map[string]bool{}
		for _, g := range plan.groups {
			if set.groupSwapOnly(g) {
				held++
				for _, key := range g.keys {
					drop[key] = true
				}
			}
		}
		if len(drop) == 0 {
			return plan, held, nil
		}
		members = slices.DeleteFunc(members, func(m retentionMember) bool { return drop[m.key] })
	}
}

// pass runs one retention pass and reports whether another is worth running in
// this lifetime. Nothing it does before the swap or the first unlink changes
// the store, and every failure leaves it as it was or fully verified.
func (p *retainer) pass(ctx context.Context, n int) (more bool) {
	started := time.Now()
	rep := RetainReport{Pass: n}
	finish := func(code string, again bool) bool {
		if code != "" {
			rep.Err = code
		}
		rep.Duration = time.Since(started)
		if rep.Err != "" || rep.Groups > 0 {
			p.report(rep)
		}
		return again
	}
	if p.trust.gate != retentionOpen {
		return false
	}
	// Trusted time is fixed for the lifetime and never exceeds the wall clock of
	// the start that wrote it: a wall clock below that mark means it was rolled
	// back since, and records written under it would look old. Skip; the clock may
	// recover before the next pass.
	if p.observeClock() {
		return finish("RETENTION_CLOCK_BEHIND", true)
	}
	p.opt.fault("pass")
	set, err := p.load(ctx)
	if err != nil {
		code := retainCode(err)
		return finish(code, errors.Is(err, errRetainAbort))
	}
	if set.idle {
		// Nothing is old enough to prune. A store still above the old builds'
		// walls inside the floor is reported, never trimmed.
		if len(set.names) > retentionWallNames || p.storeBytes(set) > retentionWallBytes {
			p.report(RetainReport{Pass: n, Unknown: true})
		}
		return false
	}
	plan, err := planRetention(p.opt.policy, p.trust, set.members)
	if err != nil {
		return finish("RETENTION_STORE_NOT_CLOSED", false)
	}
	if !plan.pass {
		rep.Unknown = plan.unknown
		if plan.unknown {
			p.report(RetainReport{Pass: n, Unknown: true})
		}
		return false
	}
	deleted := 0
	for _, g := range plan.groups {
		deleted += len(g.keys)
	}
	planned := func(pl retentionPlan) {
		rep.PlannedGroups, rep.PlannedRecords = len(pl.groups), 0
		for _, g := range pl.groups {
			rep.PlannedRecords += len(g.keys)
		}
	}
	planned(plan)
	p.passBytes = 0
	if len(set.names)-deleted <= p.opt.capacity && !p.noClone {
		rep.Path = "swap"
		err = p.swap(ctx, set, plan, &rep)
		if errors.Is(err, errNoClone) {
			// Nothing of the swap pass counts: it was only a stage.
			p.noClone, err = true, nil
			rep.Path = ""
			rep.Expired, rep.Groups, rep.Records = 0, 0, 0
		}
	}
	if rep.Path == "" {
		var held int
		if plan, held, err = p.planUnlink(set); err == nil && !plan.pass {
			// Every group the ages release is an output group, which only a swap
			// can remove, and this pass cannot swap.
			rep.Held = held
			return finish("RETENTION_OUTPUT_GROUPS_HELD", false)
		} else if err == nil {
			rep.Held = held
			planned(plan)
			rep.Path = "unlink"
			err = p.unlink(ctx, set, plan, &rep)
		}
	}
	rep.Retained = len(set.snap)
	rep.Unknown = len(set.snap) > retentionWallNames || p.storeBytes(set) > retentionWallBytes
	if err != nil {
		if errors.Is(err, errSwapUnknown) {
			p.halt = true
		}
		return finish(retainCode(err), errors.Is(err, errRetainAbort))
	}
	// More to do when the plan held more than this pass completed (a batch limit,
	// an expiry the audit log could not take, a group left for a swap).
	return finish("", plan.prunable > rep.Groups)
}

func (p *retainer) storeBytes(set *retainSet) (total int64) {
	for _, s := range set.snap {
		total += s.Size
	}
	return total
}

// retainCode is the classified code a failed pass reports; it never carries a
// path or an OS message.
func retainCode(err error) string {
	switch {
	case errors.Is(err, errRetainAbort):
		return "RETENTION_PASS_ABORTED"
	case errors.Is(err, errRetainTooLarge):
		return "RETENTION_STORE_TOO_LARGE"
	case errors.Is(err, errAuditFull):
		return "RETENTION_AUDIT_FULL"
	case errors.Is(err, errUnqualified):
		return "RETENTION_STORE_NOT_QUALIFIED"
	case errors.Is(err, errSwapUnknown):
		return "RETENTION_SWAP_UNKNOWN"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "RETENTION_PASS_CANCELLED"
	}
	var f *Failure
	if errors.As(err, &f) {
		return f.Code
	}
	return "RETENTION_PASS_FAILED"
}
