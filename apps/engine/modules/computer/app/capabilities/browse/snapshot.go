package browse

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	browsing "github.com/legrch/farol/apps/engine/modules/computer/domain/browse"
)

// The bound of the bytes on the wire the desktop reads through.
const snapshotBytes = 262144

// content identifies the raw bytes of one file.
type content struct {
	workspaceID, relativePath string
	root                      port.Root
	bytes                     uint64
	sha256                    string
}

// Snapshot identifies the raw bytes of one file and returns none of them.
func (c *Capability) Snapshot(ctx context.Context, scope capability.FolderScope) (*capability.FolderContent, error) {
	reads, err := c.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.snapshot(ctx, scope.WorkspaceID, scope.RelativePath)
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.workspaceID, found.relativePath) || found.bytes > snapshotBytes {
		return nil, crossed
	}
	return &capability.FolderContent{Root: root(found.root), WorkspaceID: found.workspaceID, RelativePath: found.relativePath,
		Bytes: found.bytes, SHA256: found.sha256}, nil
}

// snapshot reads one approved file for metadata; it changes no state. It
// discloses metadata for one full native read under current owner read approval
// and a fixed lease. The native adapter owns physical root/path checks and the
// raw-byte digest; response validation is not independent native proof.
func (s *reading) snapshot(ctx context.Context, workspaceID, relativePath string) (*content, error) {
	if s == nil || s.current == nil || s.native == nil || s.clock == nil {
		return nil, browsing.Unavailable()
	}
	if err := active(ctx, s.clock.Now()); err != nil {
		return nil, err
	}
	if !authority.OwnerIdentifier(workspaceID, 120) || !browsing.Relative(relativePath) || relativePath == "." {
		return nil, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	var initial authority.Approval
	var descriptor client.Descriptor
	var target string
	var deadline time.Time
	err := s.withCurrent(ctx, func(a authority.Approval) error {
		now := s.clock.Now()
		if err := active(ctx, now); err != nil {
			return err
		}
		w, found := authority.FindApproved(a, workspaceID)
		if !found {
			return authority.Fail("AUTHORITY_PATH_DENIED", "computer-approval")
		}
		target = browsing.Join(w.Root, relativePath)
		if err := authority.AuthorizeOwnerRead(a, workspaceID, target, now); err != nil {
			return err
		}
		initial = a.Clone()
		deadline = now.Add(authority.OrdinaryExecutionLifetime)
		if a.ExpiresAt.Before(deadline) {
			deadline = a.ExpiresAt
		}
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		descriptor = client.Descriptor{FilePolicy: a.FilePolicy, WorkspaceID: w.WorkspaceID, Root: w.Root,
			ApprovedRoot: port.Root{Path: w.Root, Device: w.RootIdentity.Device, Inode: w.RootIdentity.Inode}}
		for _, e := range a.ExcludedPaths {
			if e.WorkspaceID == w.WorkspaceID && authority.Within(w.Root, e.Path) && e.Path != w.Root {
				descriptor.DeniedPaths = append(descriptor.DeniedPaths, strings.TrimPrefix(e.Path, w.Root+"/"))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := liveLease(ctx, s.clock.Now(), deadline); err != nil {
		return nil, err
	}
	readRequest := client.ReadRequest{Workspace: descriptor, RelativePath: relativePath}
	readRequest.Workspace.DeniedPaths = slices.Clone(descriptor.DeniedPaths)
	checked, err := s.native.Read(ctx, readRequest)
	if err != nil {
		return nil, snapshotNativeFailure(err)
	}
	if !fullSnapshot(checked) {
		return nil, malformed()
	}
	// Capture values before the final authority callback; never disclose text.
	bytes, digest := checked.Bytes, checked.SHA256
	var result *content
	err = s.withCurrent(ctx, func(current authority.Approval) error {
		now := s.clock.Now()
		if err := liveLease(ctx, now, deadline); err != nil {
			return err
		}
		if !authority.SameApprovalPolicy(initial, current) {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-approval")
		}
		if err := authority.AuthorizeOwnerRead(current, workspaceID, target, now); err != nil {
			return err
		}
		result = &content{workspaceID: workspaceID, relativePath: relativePath,
			root: descriptor.ApprovedRoot, bytes: bytes, sha256: digest}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := liveLease(ctx, s.clock.Now(), deadline); err != nil {
		return nil, err
	}
	return result, nil
}

func fullSnapshot(r *client.ReadResponse) bool {
	if r == nil || r.Page != nil || r.Bytes > 256*1024 || len(r.SHA256) != 64 ||
		!utf8.ValidString(r.Text) || strings.ContainsRune(r.Text, 0) {
		return false
	}
	if _, err := hex.DecodeString(r.SHA256); err != nil {
		return false
	}
	textBytes := uint64(len(r.Text))
	// Native strips exactly one initial UTF-8 BOM from text, while Bytes and
	// SHA256 cover all raw bytes. Never substitute a hash of the decoded text.
	return r.Bytes == textBytes && !strings.HasPrefix(r.Text, "\ufeff") || r.Bytes == textBytes+3
}

func snapshotNativeFailure(err error) error {
	var f *authority.Failure
	if errors.As(err, &f) && f != nil && f.Source == "native-workspace" {
		switch f.Code {
		case "WORKSPACE_INVALID_REQUEST", "WORKSPACE_POLICY_TOO_LARGE", "WORKSPACE_REQUEST_CANCELLED",
			"WORKSPACE_PATH_REFUSED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_NOT_FOUND",
			"WORKSPACE_RACE_DETECTED", "WORKSPACE_HELPER_FAILED", "WORKSPACE_FILE_TOO_LARGE",
			"WORKSPACE_NOT_TEXT", "WORKSPACE_NOT_A_FILE":
			return authority.Fail(f.Code, f.Source)
		}
	}
	return malformed()
}
