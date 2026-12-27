package client

import (
	"context"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// DeliveryProcesses reads the process table.
type DeliveryProcesses interface {
	// Self is this process.
	Self(context.Context) (delivery.Producer, error)
	// Ended is whether the process of that id that wrote a record at that time, in
	// milliseconds, certainly is no more.
	Ended(ctx context.Context, pid, written int64) bool
	// Gone is whether certainly no process has that id.
	Gone(ctx context.Context, pid int64) bool
	// Booted is when the Mac last started, in milliseconds.
	Booted() (int64, bool)
}

// DeliverySlot measures the installed application.
type DeliverySlot interface {
	// Holds is whether the application at that path is that build, by its whole
	// content. An error says that it could not be told.
	Holds(ctx context.Context, slot string, build release.Build) (bool, error)
}

// DeliveryImage holds the image whose tools judge the next package.
type DeliveryImage interface{ Select(delivery.Image) }

// ImportImage also holds the independent approval for this exact archive.
// The running desktop image cannot authorize local import.
type ImportImage interface {
	DeliveryImage
	Approves(context.Context, delivery.Image, selection.Manifest) bool
	Retains(context.Context) bool
}

// OfflineOwner borrows a single existing profile, its promotion lease and
// the application slot. Matching paths alone are not evidence of ownership.
type OfflineOwner interface {
	OfflineOwnership(ctx context.Context, root, slot string) (updater.ClosedOwnership, error)
	LegacyTasks(context.Context) (count int, newestNanos int64, err error)
	ObserveOffline(context.Context, release.HelperSelfIdentity) (updater.Closure, error)
}

// ClosedSite is what a closed update sees before it claims the profile: the
// files it was given, the installed application, the records and the desktop. The
// promotion lease of that profile is held for as long as the site is lent.
type ClosedSite interface {
	// Pending refuses while another operation or saved work waits for its owner.
	Pending(context.Context) error
	// Selected refuses files or an installed source that are not what was selected.
	Selected(context.Context) error
	// Desktop measures the one that the run marker names. It is nil only without a
	// marker. Its Checked is left to the caller.
	Desktop(context.Context) (*updater.QuitRequest, error)
	// Quit compares that desktop with its marker again, asks once for permission and
	// then sends its one normal Quit. The closure proves the end of that desktop
	// before until, which bounds the claim of the profile too. After permission was
	// given no error says that nothing happened.
	Quit(ctx context.Context, until time.Time, permit func() bool) (updater.Closure, error)
}

// OfflinePreservation saves the source and confirmed closed profile once,
// before recovery can change either. Verify checks the very same saved pair.
type OfflinePreservation interface {
	Preserve(ctx context.Context, root, slot string, source release.Build, proof updater.Closure) error
	Verify(context.Context) error
}

// LocalUpdateOwner derives the physical paths and the source identity from
// the same lifetime claim used during recovery.
type LocalUpdateOwner interface {
	OfflineOwner
	// CheckVacant refuses existing update or repair intents before a new
	// import. Only their original recovery path may settle them.
	CheckVacant(ctx context.Context, root, slot string) error
	LocalSource(ctx context.Context, expected release.Build) (home, root, slot string, running selection.Running, err error)
	LeaseIdentity(context.Context) (release.HelperIdentity, error)
	// Enclose leaves a claim of the command with its owner, once. The owner runs
	// release after the helper that it started has ended, however the command
	// ended before that. On an error nothing was taken over.
	Enclose(ctx context.Context, release func()) error
}

// LocalBackup observes the held claims through the transfer of the two leases.
// The saved pair outlives the original installed application.
type LocalBackup interface {
	OfflinePreservation
	Observe(context.Context, release.HelperSelfIdentity) (updater.Closure, error)
	VerifySaved(context.Context) error
	CheckInventory(context.Context) error
	RecoveryID() string
	ProfileDigest() string
}

type LocalImage interface {
	ImportImage
	Image() delivery.Image
}
