// Package recovery holds the native effects of Chat's closed-profile recovery
// maintenance: the exact namespace inventories, the Task directory claim, and
// the preserved archive and pending intent. It decides nothing; callers own
// selection, admission and the order of effects.
package recovery

import (
	"context"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// Pending suffixes the selected root's name to form the sibling pending intent.
const Pending = ".empty-recovery.pending"

// PendingPath is the sibling intent of root. It leaves the original Go
// parent and Chat snapshots untouched while their strict inspection claims are
// held, and it is bound to this exact root name.
func PendingPath(root string) string {
	return filepath.Join(filepath.Dir(root), filepath.Base(root)+Pending)
}

// Preservation is the evidence of one preserved Chat: the archived Chat and
// its exact inventory, the fresh Chat that replaced it, and the pending intent.
type Preservation struct {
	Archive         profile.Root
	NewChat         profile.Root
	Files           map[string]File
	PendingDigest   [32]byte
	PendingIdentity File
}

// File is the exact identity of one preserved entry; directories carry no
// digest.
type File struct {
	Device, Inode  uint64
	Mode, OwnerUID uint32
	SHA256         [32]byte
}

// Archive lends the preservation, its recheck and the prepared evidence reads
// to the recovery service as its port. Rules are the handoff store's canonical
// record rules, which the archived chain is judged by.
type Archive struct {
	Digests
	rules capability.HandoffRules
}

// NewArchive binds the record rules, so no composition can omit them.
func NewArchive(rules capability.HandoffRules) Archive { return Archive{rules: rules} }

var _ store.RecoveryArchive = Archive{}

// Preserve durably preserves the inspected empty Chat.
func (Archive) Preserve(ctx context.Context, in recovery.EmptyRecoveryInput, v recovery.EmptyRecoveryInspection, rechecks store.RecoveryRechecks) (*store.RecoveryPreservation, error) {
	p, err := preserve(ctx, in, v, rechecks)
	if err != nil {
		return nil, err
	}
	return evidence(p), nil
}

// evidence copies a preservation into its port value.
func evidence(p *Preservation) *store.RecoveryPreservation {
	files := make(map[string]store.RecoveryFile, len(p.Files))
	for name, file := range p.Files {
		files[name] = store.RecoveryFile(file)
	}
	return &store.RecoveryPreservation{Archive: recovery.RecoveryRoot(p.Archive), NewChat: recovery.RecoveryRoot(p.NewChat), Files: files, PendingDigest: p.PendingDigest, PendingIdentity: store.RecoveryFile(p.PendingIdentity)}
}

// Verify applies Verify to the preserved evidence.
func (Archive) Verify(ctx context.Context, binding recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *store.RecoveryPreservation) error {
	var preserved *Preservation
	if p != nil {
		preserved = &Preservation{Archive: profile.Root(p.Archive), NewChat: profile.Root(p.NewChat), Files: make(map[string]File, len(p.Files)), PendingDigest: p.PendingDigest, PendingIdentity: File(p.PendingIdentity)}
		for name, file := range p.Files {
			preserved.Files[name] = File(file)
		}
	}
	return Verify(ctx, profile.Binding(binding), profile.Root(computer), profile.Root(task), preserved)
}

// Pending reads the prepared pending intent.
func (Archive) Pending(in recovery.PreparedEmptyInput) (store.RecoveryFile, error) {
	file, err := pending(in)
	return store.RecoveryFile(file), err
}

// Archived reads the original Chat archive of a prepared recovery.
func (a Archive) Archived(ctx context.Context, in recovery.PreparedEmptyInput) (map[string]store.RecoveryFile, error) {
	files, err := archived(ctx, in, a.rules)
	if err != nil {
		return nil, err
	}
	converted := make(map[string]store.RecoveryFile, len(files))
	for name, file := range files {
		converted[name] = store.RecoveryFile(file)
	}
	return converted, nil
}

// PreservedArchive lends the nonempty Chat preservation and its recheck to
// the preservation service as its port.
type PreservedArchive struct{}

var _ store.PreservedArchive = PreservedArchive{}

// Preserve durably preserves the inspected nonempty Chat.
func (PreservedArchive) Preserve(ctx context.Context, in recovery.PreservedRecoveryInput, v recovery.PreservedRecoveryInspection, rechecks store.PreservedRechecks) (*store.RecoveryPreservation, error) {
	p, err := preserveNonempty(ctx, in, v, rechecks)
	if err != nil {
		return nil, err
	}
	return evidence(p), nil
}

// Verify applies Verify to the preserved evidence, as Archive does.
func (PreservedArchive) Verify(ctx context.Context, binding recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *store.RecoveryPreservation) error {
	return Archive{}.Verify(ctx, binding, computer, task, p)
}

// PreservedInventory lends the preserved profile's inventory and its exact
// namespace inspection to the preservation service as its port.
type PreservedInventory struct{}

var _ store.PreservedInventory = PreservedInventory{}

// Capture captures the preserved profile's inventory; the archive named by
// operationID must not exist yet.
func (PreservedInventory) Capture(ctx context.Context, p recovery.RecoveryProfile, operationID string, chat recovery.RecoveryRoot) (store.PreservedSnapshot, error) {
	inventory, err := capturePreserved(ctx, profile.Binding(p), operationID, profile.Root(chat))
	if err != nil {
		return nil, err
	}
	return inventory, nil
}

// Namespaces requires the exact inventory of the three roots for a handoff
// chain of steps stage pairs, none included.
func (PreservedInventory) Namespaces(ctx context.Context, computer, chat, task recovery.RecoveryRoot, steps int) error {
	return preservedNamespaces(ctx, profile.Root(computer), profile.Root(chat), profile.Root(task), steps)
}
