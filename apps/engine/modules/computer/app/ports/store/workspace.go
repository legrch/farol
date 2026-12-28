package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// FilePolicy is selected from a trusted current approval/grant snapshot. It is
// never a caller selector; native composition must use the same policy meaning.
type Descriptor struct {
	FilePolicy                  authority.FilePolicy
	WorkspaceID, Root           string
	ApprovedRoot                port.Root
	DeniedPaths, ExactFilePaths []string
}

// A nil ExactFilePaths grants a subtree; a nonnil empty slice grants no files.
// The native boundary must verify ApprovedRoot and all physical path facts.
type Range struct {
	Offset uint64
	Length uint32
}

type Page struct {
	Offset, Size uint64
	NextOffset   *uint64
}

type ReadRequest struct {
	Workspace    Descriptor
	RelativePath string
	Range        *Range
}

type ReadResponse struct {
	Text   string
	Bytes  uint64
	SHA256 string
	Page   *Page
	// FileSHA256 is the digest of the whole file of which a window shows a
	// part, empty for a whole read and for a file too large to edit.
	FileSHA256 string
	// Physical and ApprovedPhysical are the live effective-root and
	// approved-ancestor identities this read opened and rechecked (internal).
	Physical, ApprovedPhysical port.Root
}

type ListRequest struct {
	Workspace    Descriptor
	RelativePath string
}

// DirectoryBinding is returned only after the native directory/root checks.
// It is not a policy-only context or proof that a bounded listing is complete.
type DirectoryBinding struct {
	RelativePath string
	Root         string
	// ApprovedRoot is the approval record (path plus its saved, diagnostic
	// device/inode); it is not a native measurement.
	ApprovedRoot port.Root
	// Physical is the effective root's live identity measured when this
	// operation opened it. Internal only: callers compare it across the phases
	// of one operation to keep them on one directory.
	Physical port.Root
	// ApprovedPhysical is the approved ancestor's live identity measured when
	// this operation opened it (internal; see Physical).
	ApprovedPhysical port.Root
	// WritableByOthers reports that the effective root's mode grants write to
	// its group or to everyone (mode&0022), observed when this operation opened
	// it. Owner decision D49 allows such a root when the current user owns it;
	// the fact is carried so a caller can warn. It is never an authority input.
	WritableByOthers bool
}

// Unshown counts, by kind, what a listing or a search met and did not carry, so
// that a caller does not take it for absent. What the file policy or the owner's
// exclusions deny is never counted.
type Unshown struct {
	Links, HardLinks, Special, Unnamed uint32
	// A search's own: files over the size it reads or that are not text, and that
	// it stopped at its time or byte budget before every file.
	TooLarge, NotText uint32
	StoppedEarly      bool
}

type ListResponse struct {
	Binding   *DirectoryBinding
	Entries   []string
	Truncated bool
	Unshown   Unshown
}

// Reader is the bounded reads of one approved root that a task and the owner's
// browsing share. Inspect checks a selected physical directory without listing
// its contents: it proves access and binding, not a stable directory snapshot.
type Reader interface {
	Read(context.Context, ReadRequest) (*ReadResponse, error)
	List(context.Context, ListRequest) (*ListResponse, error)
	Inspect(context.Context, ListRequest) (*DirectoryBinding, error)
	Search(context.Context, SearchRequest) (*SearchResponse, error)
}

// Workspace is what the reads of a task ask of a workspace.
//
// AuthorizeReadDiagnostic checks descriptor/path policy only. It must not open
// or inspect the target and never establishes Computer authority by itself.
// BindReadDiagnostic hashes the application-owned authority snapshot without
// accessing the target; it must not retain it.
type Workspace interface {
	Reader
	AuthorizeReadDiagnostic(context.Context, ReadRequest) error
	BindReadDiagnostic(ReadRequest, ReadDiagnosticSnapshot) (string, error)
}

// Folders is what the owner's browsing asks of a workspace. GitMetadata reads
// where Git keeps the repository of a measured workspace root; no result means
// that there is nothing to approve.
type Folders interface {
	Reader
	GitMetadata(ctx context.Context, measured port.Root, historyApproved bool) (*GitMetadata, error)
}

// ScratchReader is what the self-test asks of a workspace: reads bound to the
// original handles of one run's fixture.
type ScratchReader interface {
	ReadScratch(context.Context, ReadRequest, ScratchReadBinding) (*ReadResponse, error)
	ListScratch(context.Context, ListRequest, ScratchReadBinding) (*ListResponse, error)
	SearchScratch(context.Context, SearchRequest, ScratchReadBinding) (*SearchResponse, error)
}

// Files is every read of one root. Only what composes a root holds it, and gives
// each consumer the part it asks for.
type Files interface {
	Workspace
	Folders
	ScratchReader
}

// ReadDiagnosticSnapshot is the authority a read diagnostic is bound to: the
// caller, the grant and the workspace descriptor it was admitted with.
type ReadDiagnosticSnapshot struct {
	WorkspaceID, RelativePath, AuthorityID, ComputerID string
	Identity                                           authority.Identity
	ParticipantID                                      string
	ComputerGeneration                                 uint64
	Mode                                               authority.Mode
	Descriptor                                         Descriptor
}

// ScratchReadBinding is supplied only by the private diagnostic owner holding
// both original descriptors. It grants no workspace authority.
type ScratchReadBinding struct {
	RunID           string
	Directory, File mutation.DirectoryIdentity
	DirectoryHold   ScratchDirectoryCustody
	FileHold        ScratchFileCustody
}

// GitMetadata is where Git keeps the repository of a workspace, as the grant the
// owner approves with it. Both paths equal the root's `.git` for a primary
// checkout; a linked worktree keeps them outside the root.
type GitMetadata struct{ GitDirectory, CommonDirectory string }
