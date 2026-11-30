//go:build darwin

package mutation

import (
	"context"
	"errors"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

const manifestName = "manifest.json"

// backupRoot opens retention/backup/mutations, creating it private.
func (p *retainer) backupRoot() (int, error) {
	parent, err := ensureDir(p.ret, "backup", p.uid, p.device)
	if err != nil {
		return -1, err
	}
	defer unix.Close(parent)
	return ensureDir(parent, retainClass, p.uid, p.device)
}

// freeBytes is the space available on the retention volume.
func (p *retainer) freeBytes() (uint64, bool) {
	if p.opt.free != nil {
		return p.opt.free()
	}
	var s unix.Statfs_t
	if unix.Fstatfs(p.ret, &s) != nil {
		return 0, false
	}
	return s.Bavail * uint64(s.Bsize), true
}

// backup writes the one-time backup of the class, in the first pass that deletes
// anything and before the swap or the first unlink: clones of the deleted
// groups in plan order, up to 256 MiB, and a manifest. The cap bounds the backup
// and never the prune, and neither does any failure of the backup itself: a plan
// above the cap is backed up as a prefix (RETENTION_BACKUP_PARTIAL), below 1 GiB
// free it is skipped (RETENTION_BACKUP_SKIPPED), and an error leaves it "failed";
// the manifest and the audit log record what they can and the prune proceeds. The
// manifest is written unverified; backupVerify marks it once the deletion it was
// cloned for has happened, and until then a retry whose plan changed replaces it.
// Only cancellation stops the pass.
func (p *retainer) backup(ctx context.Context, set *retainSet, plan retentionPlan, rep *RetainReport) error {
	if ctx.Err() != nil {
		return errRetainAbort
	}
	state, err := p.backupWrite(ctx, set, plan)
	if err != nil {
		if ctx.Err() != nil {
			return errRetainAbort
		}
		state = "failed"
	}
	rep.Backup = state
	return nil
}

func (p *retainer) backupWrite(ctx context.Context, set *retainSet, plan retentionPlan) (string, error) {
	dir, err := p.backupRoot()
	if err != nil {
		return "", err
	}
	defer unix.Close(dir)
	if raw, err := readFileAt(dir, manifestName, p.uid, 4<<20); err == nil {
		m := decodeManifest(raw)
		if m == nil || m.Verified || m.Released {
			return "", nil
		}
		// Unverified: a pass cloned for this plan. When every covered key is still
		// in the store the pass aborted; if any is gone its deletion began, and the
		// backup is the only copy.
		for _, key := range m.Keys {
			if _, ok := set.snap[key]; !ok {
				m.Verified = true
				out, err := encodeManifest(*m)
				if err != nil {
					return "", err
				}
				return "", writeFileAt(dir, manifestName, out)
			}
		}
		if err := unix.Unlinkat(dir, manifestName, 0); err != nil {
			return "", err
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return "", err
	}
	manifest := backupManifest{Version: 1, Class: retainClass, Build: buildRevision(), Created: p.trust.now.UTC().Round(0), Groups: len(plan.groups), Keys: []string{}}
	state := ""
	var covered []string
	// A crash between the clones and the manifest leaves clones with no manifest;
	// they are cleared and written again.
	if err := removeTree(ctx, dir, "files", 2); err != nil {
		return "", err
	}
	if free, ok := p.freeBytes(); !ok || free < backupFree {
		manifest.Reason, state = backupSkipped, "skipped"
	} else {
		files, err := ensureDir(dir, "files", p.uid, p.device)
		if err != nil {
			return "", err
		}
		defer unix.Close(files)
	groups:
		for _, g := range plan.groups {
			var size int64
			for _, key := range g.keys {
				size += set.snap[key].Size
			}
			if manifest.Bytes+size > p.opt.backupCap {
				break
			}
			for n, key := range g.keys {
				if ctx.Err() != nil {
					return "", errRetainAbort
				}
				if err := cloneFile(p.d.dir, key, files, set.snap[key], p.uid); err != nil {
					// A group is covered whole or not at all.
					for _, done := range g.keys[:n] {
						_ = unix.Unlinkat(files, done, 0)
					}
					break groups
				}
				p.opt.fault("backup-clone")
			}
			manifest.Covered++
			manifest.Files += len(g.keys)
			manifest.Bytes += size
			covered = append(covered, g.keys...)
		}
		if manifest.Covered < manifest.Groups {
			manifest.Reason, state = backupPartial, "partial"
		}
		if err := unix.Fsync(files); err != nil {
			return "", err
		}
	}
	slices.Sort(covered)
	manifest.Keys, manifest.Digest = append(manifest.Keys, covered...), keysDigest(covered)
	if manifest.Reason != "" {
		entry, line := newAuditEvent(p.trust.now, manifest.Reason, manifest.Digest)
		if err := p.auditAppend(sliceLines([]auditLine{{entry: entry, full: line, short: line}})); err != nil {
			// The reason is still in the manifest; the audit log is full or damaged.
			_ = err
		}
	}
	raw, err := encodeManifest(manifest)
	if err != nil {
		return "", err
	}
	return state, writeFileAt(dir, manifestName, raw)
}

// backupVerify marks the manifest verified once the deletion it was cloned for
// has started. A failure is harmless: the next backup attempt sees the covered
// keys gone and marks it then.
func (p *retainer) backupVerify() {
	dir, err := p.backupRoot()
	if err != nil {
		return
	}
	defer unix.Close(dir)
	raw, err := readFileAt(dir, manifestName, p.uid, 4<<20)
	if err != nil {
		return
	}
	if m := decodeManifest(raw); m != nil && !m.Verified {
		m.Verified = true
		if out, err := encodeManifest(*m); err == nil {
			_ = writeFileAt(dir, manifestName, out)
		}
	}
}

// backupTick counts this start against the backup's three, and releases the
// backup once it is more than 30 days old and three later starts have found it.
func (p *retainer) backupTick(ctx context.Context) error {
	parent, err := openPrivateDir(p.ret, "backup", p.uid, p.device)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	defer unix.Close(parent)
	dir, err := openPrivateDir(parent, retainClass, p.uid, p.device)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	defer unix.Close(dir)
	raw, err := readFileAt(dir, manifestName, p.uid, 1<<20)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	m := decodeManifest(raw)
	if m == nil || m.Released {
		return nil
	}
	m.Starts++
	if p.trust.now.Sub(m.Created) > backupKeep && m.Starts >= backupStarts {
		if err := removeTree(ctx, dir, "files", 2); err != nil {
			return err
		}
		m.Released = true
	}
	out, err := encodeManifest(*m)
	if err != nil {
		return err
	}
	return writeFileAt(dir, manifestName, out)
}

var _ = time.Now
