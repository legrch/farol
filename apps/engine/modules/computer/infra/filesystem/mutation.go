package filesystem

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

var errIdentity = errors.New("invalid identity")

// Mutable is an independent native producer. Its private syscall seam exists
// only for hermetic package tests; production always selects the platform adapter.
type Mutable struct {
	filePolicy authority.FilePolicy
	home       string
	fs         mutationFS
	protected  []fileVersion
}

func NewMutable(trustedHome string) *Mutable {
	return &Mutable{home: trustedHome, fs: nativeMutationFS()}
}

// NewMutableWithFilePolicy pairs with NewWithFilePolicy at the SAME trusted
// composition boundary. It changes filename semantics, never the publication
// guard, expected digest, descriptor validation or native transaction protocol.
func NewMutableWithFilePolicy(trustedHome string, selected authority.FilePolicy, protectedRoots ...port.Root) (*Mutable, error) {
	if _, err := NewWithFilePolicy(trustedHome, selected); err != nil {
		return nil, err
	}
	protected := make([]fileVersion, 0, len(protectedRoots))
	for _, root := range protectedRoots {
		if _, err := components(root.Path, true, false); err != nil || root.Path == "/" {
			return nil, refusal("WORKSPACE_INVALID_REQUEST")
		}
		dev, e1 := strconv.ParseUint(root.Device, 10, 64)
		ino, e2 := strconv.ParseUint(root.Inode, 10, 64)
		if e1 != nil || e2 != nil || ino == 0 {
			return nil, refusal("WORKSPACE_INVALID_REQUEST")
		}
		protected = append(protected, fileVersion{dev: dev, ino: ino})
	}
	return &Mutable{home: trustedHome, filePolicy: selected, fs: nativeMutationFS(), protected: protected}, nil
}

var _ store.ScratchWorkspace = (*Mutable)(nil)

type fileVersion struct {
	dev, ino           uint64
	mode, uid          uint32
	links              uint64
	size, mtime, ctime int64
}

func (v fileVersion) inode(w fileVersion) bool { return v.dev == w.dev && v.ino == w.ino }
func (v fileVersion) regular() bool            { return v.mode&unix.S_IFMT == unix.S_IFREG && v.links == 1 }
func (v fileVersion) candidate(w fileVersion) bool {
	return v.inode(w) && v.mode == w.mode && v.size == w.size && v.mtime == w.mtime && v.uid == w.uid
}

// Effect calls are synchronous single attempts. Read/write may transfer bounded
// chunks, never replay publication. No recursive removal or weak rename fallback.
type mutationFS interface {
	root() (int, error)
	open(int, string, int, uint32) (int, error)
	close(int)
	// closeChecked closes a descriptor whose lost close is no success.
	closeChecked(int) error
	// holdScratchFile keeps the original published inode of a scratch file.
	holdScratchFile(int, fileVersion) (store.ScratchFileCustody, error)
	stat(int) (fileVersion, error)
	lstat(int, string) (fileVersion, error)
	read(int, int) ([]byte, error)
	write(int, []byte) error
	chmod(int, uint32) error
	// inspect reads what an edit keeps of the file it replaces, keep gives it
	// to the new file before the mode is set and seal after.
	inspect(int) (keptMetadata, error)
	keep(int, keptMetadata) error
	seal(int, keptMetadata) error
	// private takes off a stage directory what its parent gave it and would
	// pass on to the files staged in it.
	private(int) error
	sync(int) error
	mkdir(int, string, uint32) error
	link(int, string, int, string) error
	swap(int, string, int, string) error
	moveExclusive(int, string, int, string) error
	unlink(int, string, bool) error
	uid() uint32
	name() (string, error)
}

func checkMutation(ctx context.Context, request store.MutationRequest, walk *mutationWalk) error {
	if ctx == nil || ctx.Err() != nil {
		return refusal("WORKSPACE_MUTATION_CANCELLED")
	}
	if request.BeforePublish == nil || request.WithPublication == nil {
		return refusal("WORKSPACE_PATH_REFUSED")
	}
	if err := request.BeforePublish(ctx); err != nil {
		return err
	}
	if err := checkScratchMutationCustody(request); err != nil {
		return err
	}
	return walk.check()
}

func checkScratchMutationCustody(request store.MutationRequest) error {
	if request.ScratchParent == nil {
		return nil
	}
	if request.ScratchDirectoryHold == nil || request.ScratchDirectoryHold.Check(request.ScratchParent.Directory) != nil {
		return refusal("WORKSPACE_MUTATION_CONFLICT")
	}
	if request.Operation.Kind() == mutation.EditKind && (request.ScratchExpectedFile == nil || request.ScratchPreviousFile == nil || request.ScratchPreviousFile.Check(*request.ScratchExpectedFile) != nil) {
		return refusal("WORKSPACE_MUTATION_CONFLICT")
	}
	return nil
}
func mutationError(code string) error { return refusal("WORKSPACE_" + code) }
func expectedHash(op mutation.Operation) *string {
	switch v := op.(type) {
	case mutation.Write:
		return v.ExpectedSHA256
	case mutation.Edit:
		hash := v.ExpectedSHA256
		return &hash
	}
	return nil
}
func (m *Mutable) policy(d store.MutationDescriptor, path string) error {
	denied := append(append([]string{}, d.DeniedPaths...), d.WriteDeniedPaths...)
	p, err := (&Workspace{homeDirectory: m.home, filePolicy: m.filePolicy}).parsePolicy(store.Descriptor{FilePolicy: d.FilePolicy, Root: d.Root, DeniedPaths: denied})
	if err != nil {
		return err
	}
	parts, err := components(path, false, false)
	if err != nil {
		return err
	}
	if p.denies(parts) {
		return refusal("WORKSPACE_PATH_REFUSED")
	}
	// Legacy callers retain their explicit Git-metadata boundary. The new root
	// policy allows ordinary named files; authority/publication guards still apply.
	for _, part := range parts {
		if m.filePolicy == authority.LegacyProtectedFiles && strings.EqualFold(part, ".git") {
			return refusal("WORKSPACE_PATH_REFUSED")
		}
	}
	return nil
}
