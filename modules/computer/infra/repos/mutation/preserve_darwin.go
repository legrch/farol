//go:build darwin

package mutation

import (
	"context"
	"errors"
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
// groups in plan order, up to a 256 MiB prefix, and a manifest. The cap bounds
// the backup and never the prune: a plan above the cap is backed up as a prefix,
// and below 1 GiB of free space the backup is skipped; the manifest and the
// audit log record the reason and the prune proceeds. Only a failure to record
// that decision stops the pass.
func (p *retainer) backup(ctx context.Context, set *retainSet, plan retentionPlan) error {
	dir, err := p.backupRoot()
	if err != nil {
		return errRetainAbort
	}
	defer unix.Close(dir)
	if _, err := readFileAt(dir, manifestName, p.uid, 1<<20); err == nil {
		return nil
	} else if !errors.Is(err, unix.ENOENT) {
		return errRetainAbort
	}
	manifest := backupManifest{Version: 1, Class: retainClass, Build: buildRevision(), Created: p.trust.now.UTC().Round(0), Groups: len(plan.groups)}
	var covered []string
	if free, ok := p.freeBytes(); !ok || free < backupFree {
		manifest.Reason = backupSkipped
	} else {
		// A crash between the clones and the manifest leaves clones with no
		// manifest; they are cleared and written again.
		if err := removeTree(ctx, dir, "files", 2); err != nil {
			return errRetainAbort
		}
		files, err := ensureDir(dir, "files", p.uid, p.device)
		if err != nil {
			return errRetainAbort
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
					return errRetainAbort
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
			manifest.Reason = backupPartial
		}
		manifest.Digest = keysDigest(covered)
		if err := unix.Fsync(files); err != nil {
			return errRetainAbort
		}
	}
	if manifest.Reason != "" {
		_, line := newAuditEvent(p.trust.now, manifest.Reason, manifest.Digest)
		entry, _ := newAuditEvent(p.trust.now, manifest.Reason, manifest.Digest)
		if err := p.auditAppend([]auditLine{{entry: entry, full: line, short: line}}); err != nil {
			return errRetainAbort
		}
	}
	raw, err := encodeManifest(manifest)
	if err != nil || writeFileAt(dir, manifestName, raw) != nil {
		return errRetainAbort
	}
	return nil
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
