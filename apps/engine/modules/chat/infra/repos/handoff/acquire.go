//go:build darwin || linux

package handoff

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// The existing opener may create/sync a claim. This opener only acquires the
// existing descriptors/lock; all physical checks, reads and close reuse disk.
func openClosedInspectionDisk(ctx context.Context, roots Roots) (*disk, error) {
	uid := uint32(os.Geteuid())
	if roots.Rules == nil || !opaque.Valid(roots.ProfileID) || roots.Parent.Identity.OwnerUID != uid || roots.Chat.Identity.OwnerUID != uid || roots.Parent.Identity == roots.Chat.Identity || roots.Parent.Identity.Device != roots.Chat.Identity.Device || !filepath.IsAbs(roots.Parent.Path) || filepath.Clean(roots.Parent.Path) != roots.Parent.Path || roots.Chat.Path != filepath.Join(roots.Parent.Path, "chat") {
		return nil, fail(Invalid, false)
	}
	canonical, err := filepath.EvalSymlinks(roots.Parent.Path)
	if err != nil || canonical != roots.Parent.Path {
		return nil, fail(Refused, false)
	}
	d := &disk{roots: roots, parent: -1, dir: -1, claim: -1, batch: (*os.File).Readdirnames}
	failure := func(code Code) (*disk, error) {
		if d.close() != nil {
			code = Unavailable
		}
		return nil, fail(code, code == Unknown)
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	d.parent, err = unix.Open(roots.Parent.Path, flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.parentMeta, err = descriptor.Stat(d.parent)
	if err != nil || !qualified(d.parentMeta, roots.Parent.Identity) {
		return failure(Refused)
	}
	d.dir, err = unix.Openat(d.parent, "chat", flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.dirMeta, err = descriptor.Stat(d.dir)
	if err != nil || !qualified(d.dirMeta, roots.Chat.Identity) {
		return failure(Refused)
	}
	if ctx.Err() != nil {
		return failure(Cancelled)
	}
	// As the writer's opener: evidence outranks an unobtainable claim.
	unclaimed := func() (*disk, error) {
		if d.unresolved() {
			return failure(Unknown)
		}
		return failure(Refused)
	}
	d.claim, err = unix.Openat(d.dir, claimName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return unclaimed()
	}
	d.claimMeta, err = descriptor.Stat(d.claim)
	if err != nil || !descriptor.Private(d.claimMeta, unix.S_IFREG, 0600, uid) {
		return unclaimed()
	}
	if unix.Flock(d.claim, unix.LOCK_EX|unix.LOCK_NB) != nil {
		if d.fenced() {
			return failure(Unknown)
		}
		return failure(Refused)
	}
	if err := d.check(); err != nil {
		// Preserve the classified preexisting UNKNOWN without attempting poison.
		if d.close() != nil {
			return nil, fail(Unavailable, false)
		}
		return nil, err
	}
	if ctx.Err() != nil {
		return failure(Cancelled)
	}
	return d, nil
}

type closedInspectionStepIdentity struct{ attempt, commit unix.Stat_t }

// The normal inventory validates every canonical handoff entry and gap. Add
// only the diagnostic's hidden-staging refusal; do not decode unrelated Chat
// files or interpret them as evidence.
func closedInspectionNoStaging(ctx context.Context, d *disk) error {
	if d.check() != nil {
		return fail(Unavailable, false)
	}
	fd, err := unix.Openat(d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail(Unavailable, false)
	}
	f := os.NewFile(uintptr(fd), "chat-handoff-inspection")
	before, se := descriptor.Stat(fd)
	staged := false
	readErr := d.each(ctx, f, func(name string) error {
		staged = staged || strings.HasPrefix(name, ".chat-handoff")
		return nil
	})
	after, ae := descriptor.Stat(fd)
	closed := f.Close()
	if se != nil || ae != nil || !descriptor.Same(before, d.dirMeta) || !descriptor.Stable(before, after) || readErr != nil || closed != nil || d.check() != nil {
		return fail(Unavailable, false)
	}
	if staged {
		return fail(Refused, false)
	}
	return nil
}

func withClosedInspection(ctx context.Context, roots Roots, scope journal.Scope, inspect func(ClosedInspection) error) (err error) {
	l, err := acquireClosedInspection(ctx, roots, scope)
	if err != nil {
		return err
	}
	defer func() {
		if l.Close() != nil {
			err = fail(Unavailable, false)
		}
	}()
	return closedInspectionCallback(ctx, l.value, l.Verify, inspect)
}

func acquireClosedInspection(ctx context.Context, roots Roots, scope journal.Scope) (_ *ClosedLease, err error) {
	chain, verify, close, err := acquireClosedInspectionChain(ctx, roots, func(chain closedInspectionChain) error {
		_, err := closedInspectionValue(roots, scope, chain)
		return err
	})
	if err != nil {
		return nil, err
	}
	value, _ := closedInspectionValue(roots, scope, chain)
	return &ClosedLease{value: value, verify: verify, close: close}, nil
}

func acquireInterruptedRetirementInspection(ctx context.Context, roots Roots, scope journal.Scope) (*ClosedLease, error) {
	chain, verify, close, err := acquireClosedInspectionChain(ctx, roots, func(chain closedInspectionChain) error {
		_, err := interruptedRetirementInspectionValue(roots, scope, chain)
		return err
	})
	if err != nil {
		return nil, err
	}
	value, _ := interruptedRetirementInspectionValue(roots, scope, chain)
	return &ClosedLease{value: value, verify: verify, close: close}, nil
}

func acquireTerminatedRetirementInspection(ctx context.Context, roots Roots, scope journal.Scope) (*ClosedLease, error) {
	chain, verify, close, err := acquireClosedInspectionChain(ctx, roots, func(chain closedInspectionChain) error {
		_, err := terminatedRetirementInspectionValue(roots, scope, chain)
		return err
	})
	if err != nil {
		return nil, err
	}
	value, _ := terminatedRetirementInspectionValue(roots, scope, chain)
	return &ClosedLease{value: value, verify: verify, close: close}, nil
}

func acquireAcknowledgedInspection(ctx context.Context, roots Roots, expected handoff.Binding, handoffID string) (*AcknowledgedLease, error) {
	chain, verify, close, err := acquireClosedInspectionChain(ctx, roots, func(chain closedInspectionChain) error {
		return acknowledgedInspectionQualify(chain, expected, handoffID)
	})
	if err != nil {
		return nil, err
	}
	return &AcknowledgedLease{head: copyClosedInspectionHead(chain.head), verify: verify, close: close}, nil
}

// Retain the same read-only disk and complete canonical scanner for each exact
// predicates. The ordinary public API remains consumed-only.
func acquireClosedInspectionChain(ctx context.Context, roots Roots, qualify func(closedInspectionChain) error) (_ closedInspectionChain, verify, close func() error, err error) {
	return acquireInspectionChain(ctx, roots, closedInspectionEmptyChainScan, qualify)
}

// Each private caller fixes its canonical scan and qualification policy before
// IO. Empty-only entrypoints above still use the unchanged empty-chain scanner.
func acquireInspectionChain(ctx context.Context, roots Roots, scan func(context.Context, Roots, func(context.Context, int) ([]byte, bool, error)) (closedInspectionChain, error), qualify func(closedInspectionChain) error) (_ closedInspectionChain, verify, close func() error, err error) {
	d, err := openClosedInspectionDisk(ctx, roots)
	if err != nil {
		return closedInspectionChain{}, nil, nil, err
	}
	retained := false
	defer func() {
		if !retained && d.close() != nil {
			err = fail(Unavailable, false)
		}
	}()
	// A check may classify what it cannot read as refused; positive evidence
	// of an unresolved publication keeps it unknown, now and at every recheck.
	classified := func(err error) error {
		if err != nil && d.unresolved() {
			return fail(Unknown, true)
		}
		return err
	}
	if err := classified(closedInspectionNoStaging(ctx, d)); err != nil {
		return closedInspectionChain{}, nil, nil, err
	}
	identities := make([]closedInspectionStepIdentity, 0)
	digests := make([][32]byte, 0)
	checking := false
	read := func(ctx context.Context, index int) ([]byte, bool, error) {
		var before, after closedInspectionStepIdentity
		// read checks absence/inventory for the first missing step itself. For
		// present files retain stat identity across the complete callback window.
		attemptErr := unix.Fstatat(d.dir, stepName(index, "attempt"), &before.attempt, unix.AT_SYMLINK_NOFOLLOW)
		commitErr := unix.Fstatat(d.dir, stepName(index, "commit"), &before.commit, unix.AT_SYMLINK_NOFOLLOW)
		raw, present, err := d.read(ctx, index)
		if err != nil || !present {
			return raw, present, err
		}
		if attemptErr != nil || commitErr != nil || unix.Fstatat(d.dir, stepName(index, "attempt"), &after.attempt, unix.AT_SYMLINK_NOFOLLOW) != nil || unix.Fstatat(d.dir, stepName(index, "commit"), &after.commit, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(before.attempt, after.attempt) || !descriptor.Stable(before.commit, after.commit) {
			return nil, false, fail(Unavailable, false)
		}
		digest := sha256.Sum256(raw)
		if checking {
			if index > len(identities) || !descriptor.Stable(identities[index-1].attempt, after.attempt) || !descriptor.Stable(identities[index-1].commit, after.commit) || digest != digests[index-1] {
				return nil, false, fail(Unavailable, false)
			}
		} else {
			if index > maxSteps {
				return nil, false, fail(Refused, false)
			}
			identities = append(identities, after)
			digests = append(digests, digest)
		}
		return raw, true, nil
	}
	value, err := scan(ctx, roots, read)
	if err != nil {
		return closedInspectionChain{}, nil, nil, classified(err)
	}
	if err := qualify(value); err != nil {
		return closedInspectionChain{}, nil, nil, err
	}
	checking = true
	unchanged := func() error {
		if err := closedInspectionNoStaging(ctx, d); err != nil {
			return err
		}
		current, err := scan(ctx, roots, read)
		if err != nil {
			return err
		}
		if err := qualify(current); err != nil {
			return err
		}
		parent, pe := descriptor.Stat(d.parent)
		child, ce := descriptor.Stat(d.dir)
		claim, le := descriptor.Stat(d.claim)
		if current.head.Digest != value.head.Digest || len(current.stages) != len(value.stages) || pe != nil || ce != nil || le != nil || !descriptor.Stable(d.parentMeta, parent) || !descriptor.Stable(d.dirMeta, child) || !descriptor.Stable(d.claimMeta, claim) || d.check() != nil {
			return fail(Unavailable, false)
		}
		return nil
	}
	recheck := func() error { return classified(unchanged()) }
	if err := recheck(); err != nil {
		return closedInspectionChain{}, nil, nil, err
	}
	retained = true
	return value, recheck, d.close, nil
}

func acquirePreservationInspection(ctx context.Context, roots Roots, scope journal.Scope) (*PreservationLease, error) {
	chain, verify, close, err := acquireInspectionChain(ctx, roots, preservationChainScan, func(chain closedInspectionChain) error {
		_, err := preservationValue(roots, scope, chain)
		return err
	})
	if err != nil {
		return nil, err
	}
	value, _ := preservationValue(roots, scope, chain)
	return &PreservationLease{lifetime: &ClosedLease{verify: verify, close: close}, value: value, ctx: ctx}, nil
}
