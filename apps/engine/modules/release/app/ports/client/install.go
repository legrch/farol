// The install swap places one verified staged bundle into the empty
// /Applications/Farol.app slot with a single namespace move. The Install
// interfaces here are its effects; every refusal they return is an
// installdomain.Error whose text is the code the command writes. None grants a
// retry of an unknown move.

package client

import (
	"context"
	"time"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
)

// InstallAccount is the current account's home and the fixed installer custody
// and production profile directories beneath it.
type InstallAccount struct{ Home, Custody, Profile string }

// InstallHost observes this process, its platform and its account.
type InstallHost interface {
	// Platform refuses every platform but darwin.
	Platform() error
	// Account reports the current account; an unknown account is an error.
	Account() (InstallAccount, error)
	// TargetBackend refuses unless this executable is the extracted target
	// backend inside evidence; it is never selected by environment.
	TargetBackend(evidence string) error
	// PID is this process.
	PID() int
	// Nonce is 16 fresh random bytes for the record identifier.
	Nonce() ([16]byte, error)
}

// InstallFiles is the filesystem the swap observes and holds.
type InstallFiles interface {
	// PrivateDirectory refuses anything but a 0700 directory of this user.
	PrivateDirectory(path string) error
	// ReadManifest reads a bounded regular manifest file.
	ReadManifest(path string) ([]byte, error)
	// OpenPlacement opens the evidence, staged bundle and /Applications
	// directories, in that order, without following links.
	OpenPlacement(evidence, staged string) (InstallPlacement, error)
	// Signatures verifies the bundle's backend and Electron signatures.
	Signatures(ctx context.Context, app string) error
	// OpenCustody creates or reuses the private custody directory and holds
	// its exclusive lock until Close.
	OpenCustody(dir string) (InstallCustody, error)
	// EmptySlot refuses an occupied or unobservable slot.
	EmptySlot(path string) error
	// StagedBuild reads the staged build identity file only when it is a
	// stable, bounded regular file.
	StagedBuild(staged string) ([]byte, bool)
}

// InstallPlacement holds the three placement directories until Close, which
// closes /Applications, the staged bundle and the evidence in that order.
type InstallPlacement interface {
	StageIdentity() (installdomain.Identity, error)
	ApplicationsIdentity() (installdomain.Identity, error)
	ParentIdentity() (installdomain.Identity, error)
	// VerifyStage verifies the staged tree against the manifest.
	VerifyStage(ctx context.Context, m installdomain.Manifest) error
	// Prepare flushes the staged tree to the disk and prepares the one rename
	// of staged.app into the slot. A fence refusal becomes a certain move
	// refusal before the namespace effect.
	Prepare(parent, stage, applications installdomain.Identity, until time.Time, fence func(context.Context) error) (InstallMove, error)
	// VerifyInstalled verifies the installed tree and its signatures.
	VerifyInstalled(ctx context.Context, slot string, m installdomain.Manifest) error
	Close() error
}

// InstallMove is one prepared namespace move. Run reports a failed move's
// outcome facts and returns its error unchanged.
type InstallMove interface {
	Run(ctx context.Context) (installdomain.MoveOutcome, error)
}

// InstallCustody holds the installer custody lock until Close, which unlocks
// and then closes it.
type InstallCustody interface {
	// Previous reads the current record; present is false when there is none.
	Previous() (record []byte, present bool, err error)
	// Write durably replaces the current record.
	Write(id string, record []byte) error
	Close() error
}

// InstallProfile inspects the production profile behind an empty slot.
type InstallProfile interface {
	// Acquire holds the profile's promotion lease; a nil lease means the
	// profile is absent.
	Acquire(root string) (InstallLease, error)
	// Inspect observes the profile's retained state for the candidate.
	Inspect(ctx context.Context, root, slot string, candidate installdomain.Manifest) (installdomain.ProfileState, error)
}

// InstallLease is a held promotion lease.
type InstallLease interface {
	// Recheck refuses when the lease file was replaced.
	Recheck() error
	Close() error
}

// InstallProcesses observes the running processes.
type InstallProcesses interface {
	// List is the "pid comm" process inventory.
	List(ctx context.Context) ([]byte, error)
	// Resolve is a process's executable path, "" when it has exited.
	Resolve(ctx context.Context, pid int) (string, error)
}
