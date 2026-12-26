//go:build darwin || linux

package delivery

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"golang.org/x/sys/unix"
)

var emptyLocalArchive = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}\.zip$`)

// RetireLocal accepts only a drained download from the calling producer.
// Its pending intent remains the caller's responsibility after confirmation.
func (r *Repo) RetireLocal(ctx context.Context, parent *os.File, name, digest string) error {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return errChanged
	}
	root := filepath.Join(account.HomeDir, "Library/Application Support/io.github.legrch.farol/installed-updates")
	return r.retireLocal(ctx, root, parent, name, digest, os.Getppid())
}

func (r *Repo) retireLocal(ctx context.Context, root string, parent *os.File, name, digest string, pid int) error {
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
	current := func() bool {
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
		if ready != nil {
			kept, err := codec.DecodeRetained(ready)
			if err != nil || kept.DownloadID == id || strings.HasPrefix(kept.Handle, filepath.Join(root, name)+"/") {
				return false
			}
		}
		return ctx.Err() == nil && os.Getppid() == pid && owner.Current(nil) && folder.placed() == nil
	}
	if !current() {
		return errChanged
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
			data, _, err := ReadUpTo(fd, file, 0)
			if err != nil || data == nil || !current() || sub.placed() != nil {
				return errChanged
			}
			if err = r.system.unlink(fd, file, 0); err != nil {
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
	return r.system.sync(folder.in)
}
