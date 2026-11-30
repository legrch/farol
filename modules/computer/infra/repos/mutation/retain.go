package mutation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Retention values of the executor (doc 39). The planner owns the ages and the
// trigger thresholds; these bound how much one lifetime may do and how the side
// stores stay small.
const (
	// retainPasses is the most passes one lifetime runs, a minute apart at least.
	retainPasses   = 8
	retainInterval = time.Minute
	// retainDelay keeps the first pass off the start's critical path.
	retainDelay = 5 * time.Second
	// retainWindow is the writer-mutex budget of one swap or unlink batch.
	retainWindow = 500 * time.Millisecond
	// retainDelta is the most records written between the first listing and the
	// writer-mutex window that the window still clones; more aborts the pass.
	retainDelta = 64
	// retainCapacity is the most retained records a swap pass takes: its cost
	// grows with them (S2 clones and S3 qualifies every one). Above it the
	// unlink path prunes whatever it can delete child first. Measured by the
	// timing test: 17,200 files took a 10 s pass with an 82 ms writer window, and
	// the cost is linear, about 0.55 ms per file (see the module page).
	retainCapacity = 16384
	// retainNames bounds the listing one pass holds; a larger store is reported.
	retainNames = 1 << 19
	// retainBatch bounds the files one unlink batch removes under the mutex.
	retainBatch = 64
	// The audit log: segments of 4 MiB, at most eight, entries kept 180 days.
	auditSegment  = 4 << 20
	auditSegments = 8
	auditKeep     = 180 * 24 * time.Hour
	// The one-time backup: a 256 MiB prefix, kept 30 days and three starts,
	// skipped below 1 GiB of free space. The cap bounds the backup, never a prune.
	backupBytes  = 256 << 20
	backupKeep   = 30 * 24 * time.Hour
	backupStarts = 3
	backupFree   = 1 << 30
	// quarantineKeep is how long the one quarantine slot holds a run directory
	// that could not be proved either way.
	quarantineKeep = 30 * 24 * time.Hour
	// Failure codes the audit and the manifest record.
	backupSkipped = "RETENTION_BACKUP_SKIPPED"
	backupPartial = "RETENTION_BACKUP_PARTIAL"
	// retainClass is the one class this executor serves; sessions and
	// participants keep their own run directories (doc 39).
	retainClass = "mutations"
)

// RetainOptions starts the asynchronous retention of mutation history. The
// fields below are the only ones composition sets; tuning for tests is private.
type RetainOptions struct {
	// Selection binds the owner, profile and computer every retained record
	// must carry; a record of another binding is never touched.
	Selection SettledSelection
	// Report, when set, is called from the retention goroutine after each pass
	// that removed or expired groups and when a pass failed. It must return
	// quickly and never call back into the repository.
	Report func(RetainReport)
	// Diagnostics, when set, receives one line per report: counts and classified
	// codes only, never a path or record content. Composition passes its
	// diagnostics writer, so the outcomes are not discarded.
	Diagnostics io.Writer

	// Test seams. Zero values select the production behavior.
	policy     retentionPolicy
	now        func() time.Time
	born       func() (time.Time, bool)
	delay      time.Duration
	interval   time.Duration
	passes     int
	capacity   int
	backupCap  int64
	free       func() (uint64, bool)
	fault      func(point string)
	hold       func()
	noClone    bool
	rename     func(computer, run int) error
	probeFails func() bool
	names      int
	window     time.Duration
}

// RetainReport describes what one retention step did. It carries no path and
// no record content.
type RetainReport struct {
	// Pass is the 1-based pass of this lifetime; zero for a start-time event.
	Pass int
	// Groups and Records count what the pass removed.
	Groups, Records int
	// Expired counts protected groups the pass removed at their 30 days; their
	// bytes are in the audit log first. The desktop notice follows this count.
	Expired int
	// Unknown reports that the store still exceeds the old builds' walls after
	// the pass; it never deletes anything the ages keep.
	Unknown bool
	// Path is "swap", "unlink" or empty when no pass ran.
	Path string
	// Duration is the whole pass, Window the writer-mutex time it held.
	Duration, Window time.Duration
	// PlannedGroups and PlannedRecords are what the plan selected; Groups and
	// Records, Expired above, are what was actually removed.
	PlannedGroups, PlannedRecords int
	// Held counts groups left for a swap by the unlink path.
	Held int
	// Retained is the number of records in the store after the pass.
	Retained int
	// Backup is "", "partial", "skipped" or "failed" for the pass that wrote the
	// one-time backup.
	Backup string
	// Err is a classified failure code, empty on success. A failed pass never
	// fails the start and is retried by the next pass or start.
	Err string
}

// RetainResult is the final summary of one lifetime, sent once to the channel
// Retain returns.
type RetainResult struct {
	Reports []RetainReport
	// Gate is why no age prune ran at this start, "" when pruning was open.
	Gate string
}

func (o RetainOptions) defaulted() RetainOptions {
	if o.now == nil {
		o.now = time.Now
	}
	if o.delay == 0 {
		o.delay = retainDelay
	}
	if o.delay < 0 {
		o.delay = 0
	}
	if o.interval <= 0 {
		o.interval = retainInterval
	}
	if o.passes <= 0 || o.passes > retainPasses {
		o.passes = retainPasses
	}
	if o.capacity <= 0 {
		o.capacity = retainCapacity
	}
	if o.names <= 0 {
		o.names = retainNames
	}
	if o.backupCap <= 0 {
		o.backupCap = backupBytes
	}
	if o.fault == nil {
		o.fault = func(string) {}
	}
	if o.hold == nil {
		o.hold = func() {}
	}
	o.policy = o.policy.bounded()
	return o
}

// retainLife is the lifetime of the retention goroutine of one Repository: it
// starts at most once, and stop cancels it and waits, so Close never releases a
// descriptor the goroutine still borrows.
type retainLife struct {
	mu      sync.Mutex
	started bool
	stopped bool
	cancel  context.CancelFunc
	done    chan struct{}
}

// begin claims the one start; it reports false when a retention already ran.
func (l *retainLife) begin(cancel context.CancelFunc, done chan struct{}) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.started || l.stopped {
		return false
	}
	l.started, l.cancel, l.done = true, cancel, done
	return true
}

func (l *retainLife) stop() {
	l.mu.Lock()
	l.stopped = true
	cancel, done := l.cancel, l.done
	l.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// retainInode names one directory by device and inode.
type retainInode struct {
	Dev uint64 `json:"dev"`
	Ino uint64 `json:"ino"`
}

// retainPlanFile is plan.json: the original and the stage tree, and what the
// pass deletes. It is published by temp file, fsync, rename and directory
// fsync, so a reader sees it whole or not at all.
type retainPlanFile struct {
	Version  int         `json:"version"`
	Class    string      `json:"class"`
	Original retainInode `json:"original"`
	Stage    retainInode `json:"stage"`
	Deleted  []string    `json:"deleted"`
	Expired  []string    `json:"expired"`
}

func (p retainPlanFile) valid() bool {
	if p.Version != 1 || p.Class != retainClass || p.Original == (retainInode{}) || p.Stage == (retainInode{}) || p.Original == p.Stage || p.Deleted == nil || p.Expired == nil {
		return false
	}
	for _, list := range [][]string{p.Deleted, p.Expired} {
		if !slices.IsSorted(list) {
			return false
		}
		for _, key := range list {
			if !validRetainKey(key) {
				return false
			}
		}
	}
	return true
}

func validRetainKey(name string) bool {
	if len(name) != 69 || name[64:] != ".json" {
		return false
	}
	for _, ch := range name[:64] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func encodeRetainPlan(p retainPlanFile) ([]byte, error) {
	raw, err := json.Marshal(p)
	return append(raw, '\n'), err
}

// decodeRetainPlan returns nil for anything but the exact bytes
// encodeRetainPlan writes, so a corrupt plan is quarantined, never trusted.
func decodeRetainPlan(raw []byte) *retainPlanFile {
	var p retainPlanFile
	if decodeStrict(raw, &p) != nil || !p.valid() {
		return nil
	}
	if again, err := encodeRetainPlan(p); err != nil || !bytes.Equal(again, raw) {
		return nil
	}
	return &p
}

// auditMember is one record of an expired group. Raw is empty on a digest-only
// entry.
type auditMember struct {
	Key    string    `json:"key"`
	Size   int64     `json:"size"`
	MTime  time.Time `json:"mtime"`
	SHA256 string    `json:"sha256"`
	Raw    []byte    `json:"raw,omitempty"`
}

// auditEntry is one line of audit.jsonl: an expired group, or an event such as a
// skipped backup. ID is the SHA-256 of the group's keys and bytes, so a retried
// pass appends nothing twice.
type auditEntry struct {
	Version  int           `json:"version"`
	Event    string        `json:"event"`
	ID       string        `json:"id"`
	Written  time.Time     `json:"written"`
	Reason   string        `json:"reason,omitempty"`
	Retained bool          `json:"bytes_retained"`
	Group    []auditMember `json:"group,omitempty"`
}

const (
	auditExpired = "expired"
	auditEvent   = "event"
)

// auditEntryID is the id of a group: the digest of every member's key, size,
// mtime and the SHA-256 of its bytes. It is computed from digests, so a
// digest-only entry reproduces it exactly like a full one, and a damaged key,
// size, mtime or digest changes it.
func auditEntryID(group []auditMember) string {
	h := sha256.New()
	for _, m := range group {
		h.Write([]byte(m.Key))
		h.Write([]byte{0})
		h.Write([]byte(m.SHA256))
		h.Write([]byte{0})
		h.Write([]byte(strconv.FormatInt(m.Size, 10)))
		h.Write([]byte{0})
		h.Write([]byte(m.MTime.UTC().Format(time.RFC3339Nano)))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// newAuditEntry builds the full entry of one expiring group. members are the
// group's records in key order with their exact stored bytes.
func newAuditEntry(written time.Time, keys []string, sizes []int64, mtimes []time.Time, raws [][]byte) (auditEntry, []byte) {
	e := auditEntry{Version: 1, Event: auditExpired, Written: written.UTC().Round(0), Retained: true}
	for n, key := range keys {
		digest := sha256.Sum256(raws[n])
		e.Group = append(e.Group, auditMember{Key: key, Size: sizes[n], MTime: mtimes[n].UTC().Round(0), SHA256: hex.EncodeToString(digest[:]), Raw: raws[n]})
	}
	e.ID = auditEntryID(e.Group)
	line, _ := json.Marshal(e)
	return e, append(line, '\n')
}

// digestOnly is the entry of a group whose bytes no longer fit the audit
// bound: its keys, sizes, mtimes and digests, with bytes_retained false.
func (e auditEntry) digestOnly() (auditEntry, []byte) {
	e.Retained = false
	group := make([]auditMember, len(e.Group))
	for n, m := range e.Group {
		m.Raw = nil
		group[n] = m
	}
	e.Group = group
	line, _ := json.Marshal(e)
	return e, append(line, '\n')
}

// newAuditEvent is the entry of a retention event with no group bytes.
func newAuditEvent(written time.Time, reason string, detail string) (auditEntry, []byte) {
	// The id carries no time, so a retried pass records the same event once.
	sum := sha256.Sum256([]byte(auditEvent + "\x00" + reason + "\x00" + detail))
	e := auditEntry{Version: 1, Event: auditEvent, ID: hex.EncodeToString(sum[:]), Written: written.UTC().Round(0), Reason: reason}
	line, _ := json.Marshal(e)
	return e, append(line, '\n')
}

// backupManifest is retention/backup/mutations/manifest.json.
type backupManifest struct {
	Version int       `json:"version"`
	Class   string    `json:"class"`
	Build   string    `json:"build"`
	Created time.Time `json:"created"`
	// Groups is the planned deletion of the first pass; Covered how many of
	// those groups, in plan order, the backup holds.
	Groups  int   `json:"groups"`
	Covered int   `json:"covered"`
	Files   int   `json:"files"`
	Bytes   int64 `json:"bytes"`
	// Digest is the SHA-256 of the covered keys, sorted and newline-joined.
	Digest string `json:"digest"`
	// Reason is empty for a full backup, else backupPartial or backupSkipped.
	Reason string `json:"reason,omitempty"`
	// Starts counts fresh starts that found this manifest.
	Starts   int  `json:"starts"`
	Released bool `json:"released"`
	// Keys are the covered records and Verified says the deletion they were
	// cloned for has begun: an unverified manifest whose keys are all still in
	// the store belongs to a pass that aborted, and is replaced.
	Keys     []string `json:"keys"`
	Verified bool     `json:"verified"`
}

func encodeManifest(m backupManifest) ([]byte, error) {
	raw, err := json.MarshalIndent(m, "", "  ")
	return append(raw, '\n'), err
}

func decodeManifest(raw []byte) *backupManifest {
	var m backupManifest
	if decodeStrict(raw, &m) != nil || m.Version != 1 || m.Class != retainClass || m.Created.IsZero() || m.Starts < 0 || m.Keys == nil {
		return nil
	}
	if again, err := encodeManifest(m); err != nil || !bytes.Equal(again, raw) {
		return nil
	}
	return &m
}

// keysDigest is the manifest digest of a key set.
func keysDigest(keys []string) string {
	sorted := slices.Clone(keys)
	slices.Sort(sorted)
	h := sha256.New()
	for _, key := range sorted {
		h.Write([]byte(key))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}
