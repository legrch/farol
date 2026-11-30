//go:build darwin

package mutation

import (
	"context"
	"crypto/sha256"
	"errors"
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
	p, err := r.newRetainer(opts)
	if err != nil {
		return refuse("layout")
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	if !r.retain.begin(cancel, done) {
		cancel()
		_ = unix.Close(p.ret)
		return refuse("started")
	}
	go func() {
		defer close(done)
		defer cancel()
		result := p.run(runCtx)
		_ = unix.Close(p.ret)
		out <- result
		close(out)
	}()
	return out
}

// newRetainer binds the pinned descriptors and opens the retention directory
// beside go-core, creating it private on the first run. Only the layout
// farol-state/go-core/computer is served.
func (r *Repository) newRetainer(opts RetainOptions) (*retainer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.fenced {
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
		if !more || ctx.Err() != nil || n == p.opt.passes || !p.sleep(ctx, p.opt.interval) {
			break
		}
	}
	return result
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
	p.trust = trust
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
	names, err := listNames(cls)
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
	entries, err := listNames(run)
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
	held, err := listNames(slot)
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
	if unix.Renameat(cls, name, slot, name) != nil || fullSync(slot) != nil || unix.Fsync(cls) != nil {
		return false
	}
	p.report(RetainReport{Err: "RETENTION_RUN_QUARANTINED"})
	return true
}

// ---- one pass ---------------------------------------------------------

// retainNames bounds the listing one pass holds; a larger store is not served.
const retainNames = 1 << 16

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

// listLocked stats every name of the live directory. The caller holds the
// repository mutex, so no writer is between a stage file and its link.
func (p *retainer) listLocked() (map[string]unix.Stat_t, error) {
	if p.d.check() != nil {
		return nil, unavailable()
	}
	names, err := listNames(p.d.dir)
	if err != nil || len(names) > retainNames {
		return nil, errRetainAbort
	}
	out := make(map[string]unix.Stat_t, len(names))
	for _, name := range names {
		var s unix.Stat_t
		if unix.Fstatat(p.d.dir, name, &s, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return nil, errRetainAbort
		}
		out[name] = s
	}
	return out, nil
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
	p.r.mu.Lock()
	err := p.r.ready(ctx)
	var snap map[string]unix.Stat_t
	if err == nil {
		snap, err = p.listLocked()
	}
	p.r.mu.Unlock()
	if err != nil {
		return nil, err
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
	for n, name := range set.names {
		if n%64 == 0 && ctx.Err() != nil {
			return nil, errRetainAbort
		}
		s := snap[name]
		m := retentionMember{key: name, size: s.Size, mtime: time.Unix(s.Mtim.Unix())}
		if !p.recordOK(name, s) {
			m.foreign = true
			set.members = append(set.members, m)
			continue
		}
		raw, err := p.readRecord(p.d.dir, name, s)
		if err != nil {
			return nil, err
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
// child-first removal is accepted by every build.
func (p *retainer) planUnlink(set *retainSet) (retentionPlan, error) {
	members := slices.Clone(set.members)
	for {
		plan, err := planRetention(p.opt.policy, p.trust, members)
		if err != nil || !plan.pass {
			return plan, err
		}
		held := map[string]bool{}
		for _, g := range plan.groups {
			if set.groupSwapOnly(g) {
				for _, key := range g.keys {
					held[key] = true
				}
			}
		}
		if len(held) == 0 {
			return plan, nil
		}
		members = slices.DeleteFunc(members, func(m retentionMember) bool { return held[m.key] })
	}
}

// pass runs one retention pass and reports whether another is worth running in
// this lifetime. Nothing it does before the swap or the first unlink changes
// the store, and every failure leaves it as it was or fully verified.
func (p *retainer) pass(ctx context.Context, n int) (more bool) {
	started := time.Now()
	rep := RetainReport{Pass: n}
	finish := func(code string, again bool) bool {
		rep.Err, rep.Duration = code, time.Since(started)
		if code != "" || rep.Groups > 0 {
			p.report(rep)
		}
		return again
	}
	if p.trust.gate != retentionOpen {
		return false
	}
	set, err := p.load(ctx)
	if err != nil {
		return finish(retainCode(err), errors.Is(err, errRetainAbort))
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
	rep.Retained = len(set.names) - deleted
	p.passBytes = 0
	if rep.Retained <= p.opt.capacity && !p.noClone {
		rep.Path = "swap"
		err = p.swap(ctx, set, plan, &rep)
		if errors.Is(err, errNoClone) {
			p.noClone, err = true, nil
			rep.Path = ""
		}
	}
	if rep.Path == "" {
		if plan, err = p.planUnlink(set); err == nil && !plan.pass {
			return false
		}
		if err == nil {
			rep.Path = "unlink"
			err = p.unlink(ctx, set, plan, &rep)
		}
	}
	rep.Unknown = len(set.names)-rep.Records > retentionWallNames || p.storeBytes(set)-p.passBytes > retentionWallBytes
	if err != nil {
		return finish(retainCode(err), errors.Is(err, errRetainAbort))
	}
	return finish("", plan.prunable > len(plan.groups))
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
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "RETENTION_PASS_CANCELLED"
	}
	var f *Failure
	if errors.As(err, &f) {
		return f.Code
	}
	return "RETENTION_PASS_FAILED"
}
