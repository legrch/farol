package filesystem

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

func (w *Workspace) Read(ctx context.Context, request store.ReadRequest) (*store.ReadResponse, error) {
	return w.read(ctx, request, nil)
}

// The authority snapshot as a diagnostic binding covers it, an unset path list
// apart from an empty one.
type diagnosticRecord struct {
	WorkspaceID        string           `json:"WorkspaceID"`
	RelativePath       string           `json:"RelativePath"`
	AuthorityID        string           `json:"AuthorityID"`
	ComputerID         string           `json:"ComputerID"`
	Identity           identityRecord   `json:"Identity"`
	ParticipantID      string           `json:"ParticipantID"`
	ComputerGeneration uint64           `json:"ComputerGeneration"`
	Mode               authority.Mode   `json:"Mode"`
	Descriptor         descriptorRecord `json:"Descriptor"`
}
type identityRecord struct {
	OwnerID   string `json:"OwnerID"`
	SessionID string `json:"SessionID"`
	TaskID    string `json:"TaskID"`
	TaskEpoch uint64 `json:"TaskEpoch"`
}
type descriptorRecord struct {
	FilePolicy     authority.FilePolicy `json:"FilePolicy"`
	WorkspaceID    string               `json:"WorkspaceID"`
	Root           string               `json:"Root"`
	ApprovedRoot   approvedRootRecord   `json:"ApprovedRoot"`
	DeniedPaths    []string             `json:"DeniedPaths"`
	ExactFilePaths []string             `json:"ExactFilePaths"`
}
type approvedRootRecord struct {
	Path   string `json:"Path"`
	Device string `json:"Device"`
	Inode  string `json:"Inode"`
}

// BindReadDiagnostic hashes only the application-owned authority snapshot; it
// does not access the workspace or establish any authority.
func (w *Workspace) BindReadDiagnostic(_ store.ReadRequest, v store.ReadDiagnosticSnapshot) (string, error) {
	i, d := v.Identity, v.Descriptor
	raw, err := json.Marshal(diagnosticRecord{
		WorkspaceID: v.WorkspaceID, RelativePath: v.RelativePath, AuthorityID: v.AuthorityID, ComputerID: v.ComputerID,
		Identity:      identityRecord{OwnerID: i.OwnerID, SessionID: i.SessionID, TaskID: i.TaskID, TaskEpoch: i.TaskEpoch},
		ParticipantID: v.ParticipantID, ComputerGeneration: v.ComputerGeneration, Mode: v.Mode,
		Descriptor: descriptorRecord{FilePolicy: d.FilePolicy, WorkspaceID: d.WorkspaceID, Root: d.Root,
			ApprovedRoot: approvedRootRecord{Path: d.ApprovedRoot.Path, Device: d.ApprovedRoot.Device, Inode: d.ApprovedRoot.Inode},
			DeniedPaths:  d.DeniedPaths, ExactFilePaths: d.ExactFilePaths},
	})
	if err != nil {
		return "", err
	}
	return payloadHash(raw), nil
}

func (w *Workspace) AuthorizeReadDiagnostic(ctx context.Context, request store.ReadRequest) error {
	if err := cancelled(ctx); err != nil {
		return err
	}
	if request.Range != nil {
		return refusal("WORKSPACE_INVALID_REQUEST")
	}
	parts, err := components(request.RelativePath, false, false)
	if err != nil {
		return err
	}
	p, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return err
	}
	if p.denies(parts) || !p.permitsFile(request.RelativePath) {
		return refusal("WORKSPACE_PATH_REFUSED")
	}
	return cancelled(ctx)
}

// ReadScratch verifies the actual opened descriptors against the original
// diagnostic custody. The ordinary read policy and disclosure checks still apply.
func (w *Workspace) ReadScratch(ctx context.Context, request store.ReadRequest, binding store.ScratchReadBinding) (*store.ReadResponse, error) {
	if !validScratchReadBinding(binding) || request.RelativePath != mutation.ScratchPath(binding.RunID)+"/check.txt" || request.Range != nil {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	return w.read(ctx, request, &binding)
}

func (w *Workspace) read(ctx context.Context, request store.ReadRequest, binding *store.ScratchReadBinding) (*store.ReadResponse, error) {
	if err := cancelled(ctx); err != nil {
		return nil, err
	}
	parts, err := components(request.RelativePath, false, false)
	if err != nil {
		return nil, err
	}
	p, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return nil, err
	}
	if p.denies(parts) || !p.permitsFile(request.RelativePath) {
		return nil, pathRefusal("policy", "policy_denied")
	}
	if request.Range != nil && (request.Range.Length < 4 || request.Range.Length > maxReadBytes || request.Range.Offset > 9007199254740991) {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	root, witness, err := openedRoot(request.Workspace)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	// A negative result (missing, not a file, link) is information about the
	// tree this read opened: report it only if that tree is still the
	// approved one, so a temporarily swapped tree cannot hide a file.
	negative := func(err error) error {
		if rootErr := recheckBinding(request.Workspace, witness); rootErr != nil {
			return rootErr
		}
		return err
	}
	parent, err := walk(root, parts[:len(parts)-1])
	if err != nil {
		return nil, negative(err)
	}
	defer unix.Close(parent)
	if w.beforeTarget != nil {
		w.beforeTarget()
	}
	fd, before, err := regular(parent, parts[len(parts)-1])
	if err != nil {
		return nil, negative(err)
	}
	defer unix.Close(fd)
	checkScratch := func() bool { return binding == nil || scratchOpenedMatches(root, parent, fd, *binding) }
	if !checkScratch() {
		return nil, refusal("WORKSPACE_RACE_DETECTED")
	}
	if before.Size < 0 {
		return nil, refusal("WORKSPACE_RACE_DETECTED")
	}
	var offset uint64
	length := uint64(before.Size)
	if request.Range == nil {
		if length > maxReadBytes {
			return nil, refusal("WORKSPACE_FILE_TOO_LARGE")
		}
	} else {
		offset = request.Range.Offset
		length = uint64(request.Range.Length)
		if offset >= uint64(before.Size) {
			length = 0
		} else if length > uint64(before.Size)-offset {
			length = uint64(before.Size) - offset
		}
	}
	if offset > math.MaxInt64 {
		return nil, refusal("WORKSPACE_INVALID_REQUEST")
	}
	// A window of a file that can still be edited also names the digest of the
	// whole file, which is then read once, so that the window is cut from the
	// very bytes that were hashed.
	var raw []byte
	var fileDigest string
	if request.Range != nil && before.Size <= mutation.MaxBytes {
		whole, err := readAt(ctx, fd, 0, int(before.Size))
		if err != nil {
			return nil, err
		}
		fileDigest = payloadHash(whole)
		from := min(offset, uint64(len(whole)))
		raw = whole[from : from+length]
	} else if raw, err = readAt(ctx, fd, int64(offset), int(length)); err != nil {
		return nil, err
	}
	if w.afterRead != nil {
		w.afterRead()
	}
	after, err := stat(fd)
	if err != nil {
		return nil, refusal("WORKSPACE_RACE_DETECTED")
	}
	if !stable(before, after) || after.Nlink != 1 || !checkScratch() {
		return nil, refusal("WORKSPACE_RACE_DETECTED")
	}
	if err := recheckBinding(request.Workspace, witness); err != nil {
		return nil, err
	}
	if err := cancelled(ctx); err != nil {
		return nil, err
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, refusal("WORKSPACE_NOT_TEXT")
	}
	start, end := 0, len(raw)
	if request.Range != nil {
		for offset > 0 && start < 3 && start < len(raw) && raw[start]&0xc0 == 0x80 {
			start++
		}
		if offset+uint64(len(raw)) < uint64(before.Size) {
			for i := len(raw) - 1; i >= start && i >= len(raw)-4; i-- {
				lead := raw[i]
				if lead&0xc0 == 0x80 {
					continue
				}
				width := 1
				if lead >= 0xf0 {
					width = 4
				} else if lead >= 0xe0 {
					width = 3
				} else if lead >= 0xc0 {
					width = 2
				}
				if i+width > len(raw) {
					end = i
				}
				break
			}
		}
	}
	payload := raw[start:end]
	if !utf8.Valid(payload) {
		return nil, refusal("WORKSPACE_NOT_TEXT")
	}
	text := payload
	if offset+uint64(start) == 0 {
		text = bytes.TrimPrefix(text, []byte{0xef, 0xbb, 0xbf})
	}
	response := &store.ReadResponse{Text: string(text), Bytes: uint64(len(payload)), Physical: witness.Physical, ApprovedPhysical: witness.ApprovedPhysical}
	if request.Range == nil {
		digest := sha256.Sum256(raw)
		response.SHA256 = hex.EncodeToString(digest[:])
	} else {
		response.FileSHA256 = fileDigest
		var next *uint64
		boundary := offset + uint64(end)
		if boundary < uint64(before.Size) {
			next = &boundary
		}
		response.Page = &store.Page{Offset: offset + uint64(start), Size: uint64(before.Size), NextOffset: next}
	}
	return response, nil
}

// readAt returns the length bytes at offset. A file that ends before them
// changed under the read.
func readAt(ctx context.Context, fd int, offset int64, length int) ([]byte, error) {
	out := make([]byte, length)
	for read := 0; read < len(out); {
		if err := cancelled(ctx); err != nil {
			return nil, err
		}
		n, err := unix.Pread(fd, out[read:], offset+int64(read))
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			return nil, refusal("WORKSPACE_RACE_DETECTED")
		}
		read += n
	}
	return out, nil
}

func validScratchReadBinding(b store.ScratchReadBinding) bool {
	return mutation.ScratchLeaf(mutation.ScratchPath(b.RunID)) && b.Directory.Valid() && b.File.Valid() && b.DirectoryHold != nil && b.FileHold != nil
}

// Both descriptors are the actual objects used by the operation. The named
// checks are not a promise of continuous isolation against a same-UID process.
func scratchOpenedMatches(root, directoryFD, fileFD int, b store.ScratchReadBinding) bool {
	if !validScratchReadBinding(b) || b.DirectoryHold.Check(b.Directory) != nil || b.FileHold.Check(b.File) != nil {
		return false
	}
	var directory, namedDirectory, openedFile, namedFile unix.Stat_t
	return unix.Fstat(directoryFD, &directory) == nil && unix.Fstatat(root, mutation.ScratchPath(b.RunID), &namedDirectory, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		unix.Fstat(fileFD, &openedFile) == nil && unix.Fstatat(directoryFD, "check.txt", &namedFile, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		strconv.FormatUint(uint64(directory.Dev), 10) == b.Directory.Device && strconv.FormatUint(directory.Ino, 10) == b.Directory.Inode &&
		stable(directory, namedDirectory) && directory.Mode&unix.S_IFMT == unix.S_IFDIR &&
		strconv.FormatUint(uint64(openedFile.Dev), 10) == b.File.Device && strconv.FormatUint(openedFile.Ino, 10) == b.File.Inode &&
		stable(openedFile, namedFile) && openedFile.Mode&unix.S_IFMT == unix.S_IFREG && openedFile.Nlink == 1
}
