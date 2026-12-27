package execution

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	identitynative "github.com/legrch/farol/apps/engine/modules/release/infra/native/identity"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/move"
	treenative "github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
	"golang.org/x/sys/unix"
	"os"
	"strconv"
)

func (r *runtime) location(entry client.HelperRecoveryEntry) (move.Location, error) {
	f := r.config.Files
	parent := move.Directory{File: f.Operation, Identity: move.Identity{Device: f.OperationIdentity.Device, Inode: f.OperationIdentity.Inode}}
	name := ""
	switch entry {
	case client.EntryApp:
		parent = move.Directory{File: f.Applications, Identity: move.Identity{Device: f.ApplicationsIdentity.Device, Inode: f.ApplicationsIdentity.Inode}}
		if f.SharedParent {
			parent.Kind = move.SharedApplicationsParent
		}
		name = "Farol.app"
	case client.EntryStaged:
		name = "staged.app"
	case client.EntryPrevious:
		name = "previous.app"
	case client.EntryFailed:
		name = "failed.app"
	case client.EntryRejectedTarget:
		name = "rejected-target.json"
	default:
		return move.Location{}, fail("input", false, false, nil)
	}
	if parent.File == nil {
		return move.Location{}, fail("internal", true, false, nil)
	}
	return move.Location{Parent: parent, Name: name}, nil
}

type entryState struct {
	present bool
	stat    unix.Stat_t
}

func sameMetadata(a, b unix.Stat_t) bool {
	// Bundle timestamps can change independently of content on a live Mac.
	// Retain physical custody checks; the tree digest verifies content.
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Nlink == b.Nlink && a.Size == b.Size
}

// No numeric borrowed descriptor escapes Control. Only ENOENT proves absence;
// unreadability, ELOOP and dependency/cleanup failures never become absence.
func observe(ctx context.Context, location move.Location) (state entryState, result error) {
	if err := ctx.Err(); err != nil {
		return state, err
	}
	raw, err := location.Parent.File.SyscallConn()
	if err != nil {
		return state, err
	}
	var query error
	err = raw.Control(func(fd uintptr) {
		query = unix.Fstatat(int(fd), location.Name, &state.stat, unix.AT_SYMLINK_NOFOLLOW)
	})
	if err != nil {
		return entryState{}, errors.Join(query, err)
	}
	if query == unix.ENOENT {
		return entryState{}, ctx.Err()
	}
	if query != nil {
		return entryState{}, query
	}
	state.present = true
	return state, ctx.Err()
}

func snapshot(s entryState) client.HelperRecoveryEntrySnapshot {
	if !s.present {
		return client.HelperRecoveryEntrySnapshot{}
	}
	return client.HelperRecoveryEntrySnapshot{Present: true, Directory: s.stat.Mode&unix.S_IFMT == unix.S_IFDIR,
		OwnedByEffectiveUser: s.stat.Uid == uint32(os.Geteuid()),
		Identity:             release.HelperIdentity{Device: strconv.FormatUint(uint64(s.stat.Dev), 10), Inode: strconv.FormatUint(s.stat.Ino, 10)}}
}

func (r *runtime) Entries(ctx context.Context) (client.HelperRecoveryEntries, error) {
	var entries client.HelperRecoveryEntries
	err := r.invoke(ctx, "", func(c context.Context) error {
		if err := r.fence(c); err != nil {
			return err
		}
		var first [5]entryState
		for i := range first {
			location, err := r.location(client.HelperRecoveryEntry(i))
			if err != nil {
				return err
			}
			first[i], err = observe(c, location)
			if err != nil {
				return err
			}
		}
		if err := r.fence(c); err != nil {
			return err
		}
		for i := range first {
			location, err := r.location(client.HelperRecoveryEntry(i))
			if err != nil {
				return err
			}
			second, err := observe(c, location)
			if err != nil {
				return err
			}
			if second.present != first[i].present || second.present && !sameMetadata(second.stat, first[i].stat) {
				return fail("entry_replaced", false, false, nil)
			}
		}
		entries = client.HelperRecoveryEntries{App: snapshot(first[0]), Staged: snapshot(first[1]), Previous: snapshot(first[2]), Failed: snapshot(first[3]), RejectedTarget: snapshot(first[4])}
		return r.fence(c)
	})
	if err != nil {
		return client.HelperRecoveryEntries{}, err
	}
	return entries, nil
}

func pureIdentityRefusal(err error) bool {
	e, ok := err.(*identitynative.Error)
	if !ok || e == nil {
		return false
	}
	switch e.Code {
	case identitynative.Limit, identitynative.InvalidPlist, identitynative.InvalidJSON, identitynative.BundleMismatch, identitynative.BuildMismatch:
		return true
	}
	return false
}

// tree opens only the chosen fixed directory under its borrowed pinned parent.
// It owns and closes that newly opened handle; cancellation cannot abandon it.
// A negative match is returned only after all owned cleanup and final fencing.
func (r *runtime) tree(ctx context.Context, entry client.HelperRecoveryEntry, build release.HelperBuild, code ...*string) (negative bool, result error) {
	if entry == client.EntryRejectedTarget {
		return false, fail("input", false, false, nil)
	}
	location, err := r.location(entry)
	if err != nil {
		return false, err
	}
	return r.image(ctx, location, build, nil, code...)
}

// image retains the original before/held/named tree and identity checks for a
// fixed app role or internally generated private capture. No path comes from
// request data. An optional callback borrows the verified opened image.
func (r *runtime) image(ctx context.Context, location move.Location, build release.HelperBuild, fn func(*os.File, release.HelperIdentity) error, code ...*string) (negative bool, result error) {
	setCode := func(value string) {
		if len(code) == 1 && code[0] != nil {
			*code[0] = value
		}
	}
	if err := r.fence(ctx); err != nil {
		return false, err
	}
	before, err := observe(ctx, location)
	if err != nil {
		return false, err
	}
	if !before.present || before.stat.Mode&unix.S_IFMT != unix.S_IFDIR || before.stat.Uid != uint32(os.Geteuid()) {
		setCode("app_type")
		return true, r.fence(ctx)
	}
	raw, err := location.Parent.File.SyscallConn()
	if err != nil {
		return false, err
	}
	fd := -1
	var opened error
	err = raw.Control(func(parent uintptr) {
		fd, opened = unix.Openat(int(parent), location.Name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	})
	// Open racing with disappearance is an error, not an inspected mismatch.
	if err != nil || opened != nil {
		return false, errors.Join(err, opened)
	}
	app := os.NewFile(uintptr(fd), "helper-app")
	if app == nil {
		return false, errors.Join(fail("internal", true, false, nil), unix.Close(fd))
	}
	defer func() {
		if err := app.Close(); err != nil {
			negative = false
			result = errors.Join(result, err)
		}
		if err := r.fence(ctx); err != nil {
			negative = false
			result = errors.Join(result, err)
		}
	}()
	var stat unix.Stat_t
	held, err := app.SyscallConn()
	if err != nil {
		return false, err
	}
	err = held.Control(func(fd uintptr) { opened = unix.Fstat(int(fd), &stat) })
	if err != nil || opened != nil {
		return false, errors.Join(err, opened)
	}
	if !sameMetadata(stat, before.stat) {
		return false, fail("entry_replaced", false, false, nil)
	}
	verifier, err := treenative.New(location.Parent.File, app, location.Name, treenative.Expected{TreeSHA256: build.Digest, Version: build.Version, BuildID: build.BuildID}, identitynative.Verify)
	if err != nil {
		return false, err
	}
	_, err = verifier.Verify(ctx)
	if err != nil {
		if treenative.IsVerificationRefusal(err, pureIdentityRefusal) {
			setCode(inspectedTreeCode(err))
			return true, nil
		}
		return false, err
	}
	if fn != nil {
		if err := fn(app, snapshot(before).Identity); err != nil {
			return false, err
		}
		after, err := observe(ctx, location)
		if err != nil {
			return false, err
		}
		if !after.present || !sameMetadata(before.stat, after.stat) {
			return false, fail("entry_replaced", false, true, nil)
		}
	}
	return false, nil
}

// Only called AFTER the original verifier classified its own inspected
// negative result. Opaque/I/O/cleanup errors never become a clean refusal.
func inspectedTreeCode(err error) string {
	var identity *identitynative.Error
	if errors.As(err, &identity) && identity != nil {
		switch identity.Code {
		case identitynative.BundleMismatch:
			return "bundle_identity"
		case identitynative.BuildMismatch:
			return "build_identity"
		}
	}
	var tree *treenative.Error
	if errors.As(err, &tree) && tree != nil {
		switch tree.Code {
		case treenative.CodeDigest:
			return "digest"
		case treenative.CodeLimit:
			return "tree_limit"
		case treenative.CodeName:
			return "tree_name"
		}
	}
	return "tree_mismatch"
}

func (r *runtime) MatchesTree(ctx context.Context, entry client.HelperRecoveryEntry, build release.HelperBuild) (bool, error) {
	negative := false
	err := r.invoke(ctx, "", func(c context.Context) error { var err error; negative, err = r.tree(c, entry, build); return err })
	return err == nil && !negative, err
}
func (r *runtime) VerifyTree(ctx context.Context, entry client.HelperRecoveryEntry, build release.HelperBuild) error {
	return r.invoke(ctx, "", func(c context.Context) error {
		code := "tree_mismatch"
		negative, err := r.tree(c, entry, build, &code)
		if err != nil {
			return err
		}
		if negative {
			return fail(code, false, false, nil)
		}
		return nil
	})
}

func (r *runtime) Rename(ctx context.Context, from, to client.HelperRecoveryEntry, expected release.HelperIdentity) error {
	return r.move(ctx, from, to, expected, release.HelperIdentity{}, false)
}

// Check the birth time as well as the inode after measurement and again
// before exchange. A removed directory's inode can be reused.
func (r *runtime) checkStaged() error {
	request := r.config.Request
	if request.StagedIdentity == (release.HelperIdentity{}) {
		return nil
	}
	observed, mode, uid, err := deliveryrepo.Metadata(int(r.config.Files.Operation.Fd()), "staged.app")
	if err != nil || mode&unix.S_IFMT != unix.S_IFDIR || mode&0722 != 0700 || int(uid) != os.Geteuid() ||
		observed.Device != request.StagedIdentity.Device || observed.Inode != request.StagedIdentity.Inode || observed.Birth != request.StagedBirth {
		return fail("entry_replaced", false, false, err)
	}
	return nil
}

func (r *runtime) Exchange(ctx context.Context, left, right client.HelperRecoveryEntry, leftID, rightID release.HelperIdentity) error {
	return r.move(ctx, left, right, leftID, rightID, true)
}
func (r *runtime) move(ctx context.Context, left, right client.HelperRecoveryEntry, leftID, rightID release.HelperIdentity, exchange bool) error {
	kind := "rename:"
	if exchange {
		kind = "exchange:"
	}
	key := kind + strconv.Itoa(int(left)) + ":" + strconv.Itoa(int(right))
	return r.invoke(ctx, key, func(c context.Context) error {
		if left == client.EntryRejectedTarget || right == client.EntryRejectedTarget {
			return fail("input", false, false, nil)
		}
		l, err := r.location(left)
		if err != nil {
			return err
		}
		rightLocation, err := r.location(right)
		if err != nil {
			return err
		}
		identity := func(i release.HelperIdentity) move.Identity {
			return move.Identity{Device: i.Device, Inode: i.Inode}
		}
		var op *move.Operation
		if exchange {
			if left == client.EntryApp && right == client.EntryStaged {
				if err := r.checkStaged(); err != nil {
					return err
				}
			}
			op, err = move.PrepareExchange(l, rightLocation, identity(leftID), identity(rightID), r.until, r.fence)
		} else {
			op, err = move.PrepareRename(l, rightLocation, identity(leftID), r.until, r.fence)
		}
		if err != nil {
			return err
		}
		err = op.Run(c)
		if err == nil {
			r.effected = true
		}
		return err
	})
}
