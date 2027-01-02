package filesystem

import (
	"bytes"
	"context"
	"math"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/pkg/descriptor"
)

func (w *Client) Read(ctx context.Context, request clientport.ReadParams) (*clientport.ReadResult, error) {
	return w.read(ctx, request)
}

func (w *Client) read(ctx context.Context, request clientport.ReadParams) (*clientport.ReadResult, error) {
	if err := walk.Cancelled(ctx); err != nil {
		return nil, err
	}
	parts, err := walk.Components(request.RelativePath, false, false)
	if err != nil {
		return nil, err
	}
	p, err := w.parsePolicy(request.Workspace)
	if err != nil {
		return nil, err
	}
	if p.Denies(parts) || !p.PermitsFile(request.RelativePath) {
		return nil, walk.PathRefusal("policy", "policy_denied")
	}
	if request.Range != nil && (request.Range.Length < 4 || request.Range.Length > maxReadBytes || request.Range.Offset > 9007199254740991) {
		return nil, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	root, witness, err := walk.OpenedRoot(request.Workspace)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	// A negative result (missing, not a file, link) is information about the
	// tree this read opened: report it only if that tree is still the
	// approved one, so a temporarily swapped tree cannot hide a file.
	negative := func(err error) error {
		if rootErr := walk.RecheckBinding(request.Workspace, witness); rootErr != nil {
			return rootErr
		}
		return err
	}
	parent, err := walk.Walk(root, parts[:len(parts)-1])
	if err != nil {
		return nil, negative(err)
	}
	defer unix.Close(parent)
	if w.beforeTarget != nil {
		w.beforeTarget()
	}
	fd, before, err := walk.Regular(parent, parts[len(parts)-1])
	if err != nil {
		return nil, negative(err)
	}
	defer unix.Close(fd)
	if before.Size < 0 {
		return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	var offset uint64
	length := uint64(before.Size)
	if request.Range == nil {
		if length > maxReadBytes {
			return nil, walk.Refusal("WORKSPACE_FILE_TOO_LARGE")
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
		return nil, walk.Refusal("WORKSPACE_INVALID_REQUEST")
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
		fileDigest = digest.Of(whole)
		from := min(offset, uint64(len(whole)))
		raw = whole[from : from+length]
	} else if raw, err = readAt(ctx, fd, int64(offset), int(length)); err != nil {
		return nil, err
	}
	if w.afterRead != nil {
		w.afterRead()
	}
	after, err := descriptor.Stat(fd)
	if err != nil {
		return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	if !walk.Stable(before, after) || after.Nlink != 1 {
		return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
	}
	if err := walk.RecheckBinding(request.Workspace, witness); err != nil {
		return nil, err
	}
	if err := walk.Cancelled(ctx); err != nil {
		return nil, err
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, walk.Refusal("WORKSPACE_NOT_TEXT")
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
		return nil, walk.Refusal("WORKSPACE_NOT_TEXT")
	}
	text := payload
	if offset+uint64(start) == 0 {
		text = bytes.TrimPrefix(text, []byte{0xef, 0xbb, 0xbf})
	}
	response := &clientport.ReadResult{
		Text:             string(text),
		Bytes:            uint64(len(payload)),
		Physical:         witness.Physical,
		ApprovedPhysical: witness.ApprovedPhysical,
	}
	if request.Range == nil {
		response.SHA256 = digest.Of(raw)
	} else {
		response.FileSHA256 = fileDigest
		var next *uint64
		boundary := offset + uint64(end)
		if boundary < uint64(before.Size) {
			next = &boundary
		}
		response.Page = &workspace.Page{
			Offset:     offset + uint64(start),
			Size:       uint64(before.Size),
			NextOffset: next,
		}
	}
	return response, nil
}

// readAt returns the length bytes at offset. A file that ends before them
// changed under the read.
func readAt(ctx context.Context, fd int, offset int64, length int) ([]byte, error) {
	out := make([]byte, length)
	for read := 0; read < len(out); {
		if err := walk.Cancelled(ctx); err != nil {
			return nil, err
		}
		n, err := unix.Pread(fd, out[read:], offset+int64(read))
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			return nil, walk.Refusal("WORKSPACE_RACE_DETECTED")
		}
		read += n
	}
	return out, nil
}
