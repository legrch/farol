//go:build darwin || linux

package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	downloaddomain "github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"golang.org/x/sys/unix"
)

var emptyLocalArchive = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}\.zip$`)

// RetireLocal accepts only a drained download from the calling producer.
// The claim covers both retirement and settlement of the producer's exact intent.
func (r *Repo) RetireLocal(ctx context.Context, parent *os.File, name, digest string) error {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return errChanged
	}
	root := filepath.Join(account.HomeDir, "Library/Application Support/io.github.legrch.farol/installed-updates")
	return r.retireLocal(ctx, root, parent, name, digest, os.Getppid())
}

// SettleLocal acknowledges a published supervised download without retiring it.
func (r *Repo) SettleLocal(ctx context.Context, parent *os.File, name, digest, readyDigest string) error {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) || readyDigest == "" {
		return errChanged
	}
	root := filepath.Join(account.HomeDir, "Library/Application Support/io.github.legrch.farol/installed-updates")
	return r.finishLocal(ctx, root, parent, name, digest, os.Getppid(), readyDigest)
}

func (r *Repo) retireLocal(ctx context.Context, root string, parent *os.File, name, digest string, pid int) error {
	return r.finishLocal(ctx, root, parent, name, digest, pid, "")
}

func (r *Repo) finishLocal(ctx context.Context, root string, parent *os.File, name, digest string, pid int, readyDigest string) error {
	id, ok := strings.CutPrefix(name, delivery.FolderPrefix)
	if !ok || !updater.ID(id) || parent == nil || pid <= 1 || ctx.Err() != nil {
		return errChanged
	}
	owner, err := r.Claim(root)
	if err != nil {
		return err
	}
	defer owner.Release()
	folder, err := hold(root, name)
	if err != nil {
		return err
	}
	defer folder.close()
	var st unix.Stat_t
	if unix.Fstat(int(parent.Fd()), &st) != nil || !Leads(st, folder.is) {
		return errChanged
	}
	at := int(folder.in.Fd())
	var handle string
	var archive downloaddomain.Archive
	authorized := func() bool {
		raw, _, err := Read(at, intentFile)
		if err != nil || raw == nil || digestOf(raw) != digest {
			return false
		}
		pending, err := codec.DecodeDownload(raw)
		if err != nil || pending.Download == nil {
			return false
		}
		d := pending.Download
		if d.ID != id || d.Producer.PID != int64(pid) || d.Producer.ProcessStart == nil || d.Device != folder.is.Device || d.Inode != folder.is.Inode || d.BirthtimeNS != folder.is.Birth {
			return false
		}
		ready, _, err := Read(at, readyFile)
		if err != nil {
			return false
		}
		if readyDigest != "" {
			if ready == nil || digestOf(ready) != readyDigest || d.Phase != string(delivery.Verifying) {
				return false
			}
			kept, err := codec.DecodeRetained(ready)
			if err != nil || kept.DownloadID != id || kept.Operation != nil || kept.Preparation != nil || kept.HelperPresent || kept.ArchiveReleased != nil || filepath.Dir(kept.Handle) != filepath.Join(root, name, "github-updates") || !emptyLocalArchive.MatchString(filepath.Base(kept.Handle)) || filepath.Clean(kept.Handle) != kept.Handle {
				return false
			}
			var manifest struct {
				BuildID string `json:"buildId"`
				Archive string `json:"archiveSha256"`
				Size    int64  `json:"archiveSize"`
			}
			if json.Unmarshal(kept.Manifest, &manifest) != nil || manifest.BuildID != pending.BuildID || manifest.Archive != pending.ArchiveSHA256 {
				return false
			}
			handle = kept.Handle
			archive = downloaddomain.Archive{Size: manifest.Size, SHA256: manifest.Archive}
		} else if ready != nil {
			kept, err := codec.DecodeRetained(ready)
			if err != nil || kept.DownloadID == id || strings.HasPrefix(kept.Handle, filepath.Join(root, name)+"/") {
				return false
			}
		}
		return ctx.Err() == nil && os.Getppid() == pid && owner.Current(nil)
	}
	current := func() bool { return authorized() && folder.placed() == nil }
	if !current() {
		return errChanged
	}
	if readyDigest != "" {
		held, err := stage.New().Open(filepath.Join(root, name), handle, archive)
		if err != nil {
			return errChanged
		}
		defer held.Close()
		if !current() || !held.Unchanged() || r.drop(folder.in, intentFile) != nil || !held.Unchanged() || !owner.Current(nil) || !r.absentIn(at, intentFile) {
			return errChanged
		}
		return nil
	}
	entries, err := folder.itself.Readdirnames(-1)
	if err != nil || len(entries) > 1 {
		return errChanged
	}
	if len(entries) == 1 {
		const archives = "github-updates"
		if entries[0] != archives {
			return errChanged
		}
		sub, err := hold(filepath.Join(root, name), archives)
		if err != nil {
			return err
		}
		defer sub.close()
		if unix.Fstat(int(sub.in.Fd()), &st) != nil || !Leads(st, folder.is) {
			return errChanged
		}
		files, err := sub.itself.Readdirnames(-1)
		if err != nil || len(files) > 1 {
			return errChanged
		}
		if len(files) == 1 {
			file := files[0]
			if !emptyLocalArchive.MatchString(file) {
				return errChanged
			}
			fd := int(sub.itself.Fd())
			if err := r.takeEmpty(fd, file, func() bool { return current() && sub.placed() == nil }); err != nil {
				return err
			}
		}
		if r.system.sync(sub.itself) != nil || !current() || sub.placed() != nil {
			return errChanged
		}
		if err = r.system.unlink(int(folder.itself.Fd()), archives, unix.AT_REMOVEDIR); err != nil {
			return err
		}
	}
	if r.system.sync(folder.itself) != nil || !current() {
		return errChanged
	}
	if err = r.system.unlink(at, name, unix.AT_REMOVEDIR); err != nil {
		return err
	}
	if r.system.sync(folder.in) != nil || !authorized() || !r.absentIn(at, name) {
		return errChanged
	}
	return r.drop(folder.in, intentFile)
}

// Never unlink the public archive name. Move it exclusively to a fresh name
// under the same held directory, then prove it is still our empty file.
func (r *Repo) takeEmpty(at int, name string, current func() bool) error {
	fd, err := unix.Openat(at, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var before unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0077 != 0 || before.Size != 0 || before.Nlink != 1 || int(before.Uid) != os.Getuid() || !current() {
		return errChanged
	}
	temporary := ".retiring-" + r.ID()
	if err = r.system.exclusive(at, name, temporary); err != nil {
		return err
	}
	var moved, named unix.Stat_t
	if !current() || !r.absentIn(at, name) || unix.Fstat(fd, &moved) != nil || unix.Fstatat(at, temporary, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !same(moved, named) || moved.Dev != before.Dev || moved.Ino != before.Ino || moved.Mode != before.Mode || moved.Uid != before.Uid || moved.Nlink != 1 || moved.Size != 0 {
		// Restore only if the previous name remains vacant.
		return errors.Join(errChanged, r.system.exclusive(at, temporary, name))
	}
	return r.system.unlink(at, temporary, 0)
}
