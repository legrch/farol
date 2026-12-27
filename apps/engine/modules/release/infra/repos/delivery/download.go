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
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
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
	compatibleReady := func() bool {
		ready, _, err := Read(at, readyFile)
		if err != nil {
			return false
		}
		if ready == nil {
			return true
		}
		kept, err := codec.DecodeRetained(ready)
		return err == nil && kept.DownloadID != id && !strings.HasPrefix(kept.Handle, filepath.Join(root, name)+"/")
	}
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
			var valid bool
			handle, archive, valid = localArchive(ready, pending, filepath.Join(root, name))
			if !valid {
				return false
			}
		} else if !compatibleReady() {
			return false
		}
		return ctx.Err() == nil && os.Getppid() == pid && owner.Current(nil)
	}
	current := func() bool { return authorized() && folder.placed() == nil }
	if !current() {
		return errChanged
	}
	owned := func() bool { return ctx.Err() == nil && os.Getppid() == pid && owner.Current(nil) }
	if readyDigest != "" {
		held, err := stage.New().OpenContext(ctx, filepath.Join(root, name), handle, archive)
		if err != nil {
			return errChanged
		}
		defer held.Close()
		keep := func() bool {
			return owned() && folder.placed() == nil && held.Unchanged() && r.readyMatches(at, readyDigest)
		}
		if !current() || r.retireWitness(folder.in, intentFile, digest, keep) != nil || r.system.sync(folder.in) != nil || !keep() || !r.settledPair(at, readyDigest) {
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
	keep := func() bool { return owned() && r.absentIn(at, name) && compatibleReady() }
	if err := r.retireWitness(folder.in, intentFile, digest, keep); err != nil {
		return err
	}
	if r.system.sync(folder.in) != nil || !keep() || !r.absentIn(at, intentFile) {
		return errChanged
	}
	return nil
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

func localArchive(ready []byte, pending *codec.DownloadIntent, directory string) (string, downloaddomain.Archive, bool) {
	kept, err := codec.DecodeRetained(ready)
	if err != nil || kept.DownloadID != pending.Download.ID || kept.Operation != nil || kept.Preparation != nil || kept.HelperPresent || kept.ArchiveReleased != nil || filepath.Dir(kept.Handle) != filepath.Join(directory, "github-updates") || !emptyLocalArchive.MatchString(filepath.Base(kept.Handle)) || filepath.Clean(kept.Handle) != kept.Handle {
		return "", downloaddomain.Archive{}, false
	}
	var manifest struct {
		BuildID string `json:"buildId"`
		Archive string `json:"archiveSha256"`
		Size    int64  `json:"archiveSize"`
	}
	if json.Unmarshal(kept.Manifest, &manifest) != nil || manifest.BuildID != pending.BuildID || manifest.Archive != pending.ArchiveSHA256 {
		return "", downloaddomain.Archive{}, false
	}
	return kept.Handle,
		downloaddomain.Archive{Size: manifest.Size, SHA256: manifest.Archive}, true
}

// replaceable is the download of a ready record that a new offer may replace.
func replaceable(ready []byte, root string) (string, bool) {
	kept, err := codec.DecodeRetained(ready)
	if err != nil || !keptOf(*kept).Plain(root) {
		return "", false
	}
	return kept.DownloadID, true
}

const exchangeFile = ".ready-exchange"

var localTemporary = regexp.MustCompile(`^(ready|download-pending)\.json\.[a-f0-9]{24}$`)

// The supervisor checks the approved build and the exact record digest
// together. Only that digest crosses this legacy publication boundary.
// Read the pinned original as retained data, but admit the candidate under
// the current publication policy. A withdrawn helper may be explicitly null.
func replacementSource(before, candidate []byte) (string, selection.Kept, bool) {
	original, err := codec.DecodeRetained(before)
	if err != nil || original.DownloadID == "" {
		return "", selection.Kept{}, false
	}
	pin := signature.Pinned()
	prior, reason := selection.Readmit(keptOf(*original).Saved(), pin)
	if reason != "" || prior.Engaged {
		return "", selection.Kept{}, false
	}
	// localArchive has already checked the candidate against the pending
	// download and excluded operations, preparations and helper records.
	next, err := codec.DecodeRetained(candidate)
	if err != nil || next.DownloadID == original.DownloadID {
		return "", selection.Kept{}, false
	}
	published, ok := selection.ReadPublished(next.Manifest, pin)
	identity := func(handle string, m selection.Manifest) update.Package {
		return update.Package{Handle: handle, BuildID: m.BuildID, ArchiveSHA256: m.ArchiveSha256, ArtifactSHA256: m.ArtifactSha256}
	}
	if !ok || identity(next.Handle, published).Repeats(identity(prior.Handle, prior.Manifest)) {
		return "", selection.Kept{}, false
	}
	return delivery.FolderPrefix + original.DownloadID, prior, true
}

// PublishLocal admits only a caller-owned initial intent or the ready record
// of its verifying download. The caller has synced the temporary file.
func (r *Repo) PublishLocal(ctx context.Context, parent *os.File, temporary, digest, pending, previous string) error {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return errChanged
	}
	root := filepath.Join(account.HomeDir, "Library/Application Support/io.github.legrch.farol/installed-updates")
	return r.publishLocal(ctx, root, parent, temporary, digest, pending, previous)
}

func (r *Repo) publishLocal(ctx context.Context, root string, parent *os.File, temporary, digest, pending, previous string) error {
	pid := os.Getppid()
	if parent == nil || pid <= 1 || !localTemporary.MatchString(temporary) || ctx.Err() != nil {
		return errChanged
	}
	owner, err := r.Claim(root)
	if err != nil {
		return err
	}
	defer owner.Release()
	at := int(parent.Fd())
	current := func() bool {
		pinned, e := parent.Stat()
		named, err := os.Lstat(root)
		return e == nil && err == nil && named.IsDir() && os.SameFile(pinned, named) && ctx.Err() == nil && os.Getppid() == pid && owner.Current(nil)
	}
	matches := func(name, want string) bool {
		data, _, err := Read(at, name)
		return err == nil && data != nil && digestOf(data) == want
	}
	if !current() {
		return errChanged
	}
	raw, _, err := Read(at, temporary)
	if err != nil || raw == nil || digestOf(raw) != digest {
		return errChanged
	}
	target := intentFile
	if strings.HasPrefix(temporary, intentFile+".") {
		v, err := codec.DecodeDownload(raw)
		if err != nil || pending != "-" || previous != "-" || v.Download == nil || v.Download.Phase != "downloading" || v.Download.Producer.PID != int64(pid) || v.Download.Producer.ProcessStart == nil || v.Download.Device != "" {
			return errChanged
		}
	} else {
		target = readyFile
		data, _, err := Read(at, intentFile)
		if err != nil || data == nil || digestOf(data) != pending {
			return errChanged
		}
		v, err := codec.DecodeDownload(data)
		if err != nil || v.Download == nil || v.Download.Phase != "verifying" || v.Download.Producer.PID != int64(pid) || v.Download.Producer.ProcessStart == nil {
			return errChanged
		}
		f := v.Download
		name := delivery.FolderPrefix + f.ID
		folder, err := hold(root, name)
		if err != nil {
			return err
		}
		defer folder.close()
		if f.Device != folder.is.Device || f.Inode != folder.is.Inode || f.BirthtimeNS != folder.is.Birth {
			return errChanged
		}
		handle, want, ok := localArchive(raw, v, filepath.Join(root, name))
		if !ok {
			return errChanged
		}
		held, err := stage.New().OpenContext(ctx, filepath.Join(root, name), handle, want)
		if err != nil {
			return err
		}
		defer held.Close()
		prior := current
		current = func() bool {
			return prior() && folder.placed() == nil && held.Unchanged() && matches(intentFile, pending)
		}
	}
	if !matches(temporary, digest) || !current() {
		return errChanged
	}
	if previous == "-" {
		err = r.system.exclusive(at, temporary, target)
	} else {
		before, _, readErr := Read(at, readyFile)
		if _, plain := replaceable(before, root); readErr != nil || !plain || digestOf(before) != previous || !current() {
			return errChanged
		}
		name, prior, ok := replacementSource(before, raw)
		if !ok {
			return errChanged
		}
		folder, err := hold(root, name)
		if err != nil {
			return err
		}
		defer folder.close()
		want := downloaddomain.Archive{Size: prior.Manifest.ArchiveSize, SHA256: prior.Manifest.ArchiveSha256}
		held, err := stage.New().OpenContext(ctx, filepath.Join(root, name), prior.Handle, want)
		if err != nil {
			return errChanged
		}
		defer held.Close()
		candidateCurrent := current
		current = func() bool {
			return candidateCurrent() && folder.placed() == nil && held.Unchanged()
		}
		// Reading both archives can take time. Reobserve both records and
		// their parent before moving even the temporary name.
		if !matches(temporary, digest) || !matches(target, previous) || !current() {
			return errChanged
		}
		// Keep ready continuously bound. The fixed exchange name fences
		// every later claimant until both sides are proven and synced.
		if r.system.exclusive(at, temporary, exchangeFile) != nil || r.system.sync(parent) != nil || !matches(exchangeFile, digest) || !matches(target, previous) || !current() {
			return errChanged
		}
		if r.system.exchange(at, exchangeFile, target) != nil || r.system.sync(parent) != nil || !matches(target, digest) || !current() || !matches(exchangeFile, previous) {
			return errChanged
		}
		if err := r.retireWitness(parent, exchangeFile, previous, func() bool { return current() && matches(target, digest) }); err != nil {
			return errChanged
		}
	}
	if err != nil || r.system.sync(parent) != nil || !current() || !matches(target, digest) {
		return errChanged
	}
	return nil
}
