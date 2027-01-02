package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// FilePolicy is selected from a trusted current approval/grant snapshot. It is
// never a caller selector; native composition must use the same policy meaning.
// A nil ExactFilePaths grants a subtree; a nonnil empty slice grants no files.
// The native boundary must verify ApprovedRoot and all physical path facts.
type Descriptor struct {
	FilePolicy     authority.FilePolicy
	WorkspaceID    string
	Root           string
	ApprovedRoot   workspace.Root
	DeniedPaths    []string
	ExactFilePaths []string
}

type ReadParams struct {
	Workspace    Descriptor
	RelativePath string
	Range        *workspace.Range
}

type ReadResult struct {
	Text   string
	Bytes  uint64
	SHA256 string
	Page   *workspace.Page
	// FileSHA256 is the digest of the whole file of which a window shows a
	// part, empty for a whole read and for a file too large to edit.
	FileSHA256 string
	// Physical and ApprovedPhysical are the live effective-root and
	// approved-ancestor identities this read opened and rechecked (internal).
	Physical         workspace.Root
	ApprovedPhysical workspace.Root
}

type ListParams struct {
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
	ApprovedRoot workspace.Root
	// Physical is the effective root's live identity measured when this
	// operation opened it. Internal only: callers compare it across the phases
	// of one operation to keep them on one directory.
	Physical workspace.Root
	// ApprovedPhysical is the approved ancestor's live identity measured when
	// this operation opened it (internal; see Physical).
	ApprovedPhysical workspace.Root
	// WritableByOthers reports that the effective root's mode grants write to
	// its group or to everyone (mode&0022), observed when this operation opened
	// it. Owner decision D49 allows such a root when the current user owns it;
	// the fact is carried so a caller can warn. It is never an authority input.
	WritableByOthers bool
}

type ListResult struct {
	Binding   *DirectoryBinding
	Entries   []string
	Truncated bool
	Unshown   folder.Unshown
}

// Reader is the bounded reads of one approved root that a task and the owner's
// browsing share. Inspect checks a selected physical directory without listing
// its contents: it proves access and binding, not a stable directory snapshot.
type Reader interface {
	Read(context.Context, ReadParams) (*ReadResult, error)
	List(context.Context, ListParams) (*ListResult, error)
	Inspect(context.Context, ListParams) (*DirectoryBinding, error)
	Search(context.Context, SearchParams) (*SearchResult, error)
}

type BindReadDiagnosticParams struct {
	Request  ReadParams
	Snapshot ReadDiagnosticSnapshot
}

// Workspace is what the reads of a task ask of a workspace.
//
// AuthorizeReadDiagnostic checks descriptor/path policy only. It must not open
// or inspect the target and never establishes Computer authority by itself.
// BindReadDiagnostic hashes the application-owned authority snapshot without
// accessing the target; it must not retain it.
type Workspace interface {
	Reader
	AuthorizeReadDiagnostic(context.Context, ReadParams) error
	BindReadDiagnostic(BindReadDiagnosticParams) (string, error)
}

type GitMetadataParams struct {
	Measured        workspace.Root
	HistoryApproved bool
}

// Folders is what the owner's browsing asks of a workspace. GitMetadata reads
// where Git keeps the repository of a measured workspace root; no result means
// that there is nothing to approve.
type Folders interface {
	Reader
	GitMetadata(context.Context, GitMetadataParams) (*authority.GitMetadata, error)
}

// Files is every read of one root. Only what composes a root holds it, and gives
// each consumer the part it asks for.
type Files interface {
	Workspace
	Folders
}

// ReadDiagnosticSnapshot is the authority a read diagnostic is bound to: the
// caller, the grant and the workspace descriptor it was admitted with.
type ReadDiagnosticSnapshot struct {
	WorkspaceID        string
	RelativePath       string
	AuthorityID        string
	ComputerID         string
	Identity           authority.Identity
	ParticipantID      string
	ComputerGeneration uint64
	Mode               authority.Mode
	Descriptor         Descriptor
}

type FoldersSource interface {
	NativeFolders() Folders
}
type ObservationSource interface {
	Observe(process.Seal) (ObservationWorkspace, error)
}
