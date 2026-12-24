// Package lifecycle holds the states of the Computer MCP lifetime under one
// launch root and what each of them allows. An older and a newer version read
// the same markers, so no name here may change.
//
// Who is alive is never asked by process identifier: none is recorded. A member
// holds a shared kernel lock for as long as it lives, and only the exclusive
// lock proves that none is left. A marker that stays behind is history.
//
// A marker counts whole. What a write that was cut short left counts only where
// it can admit nobody and hide no living member (Stands); an older version
// refuses every such marker.
package lifecycle

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

const (
	// Directory holds the lock and the markers.
	Directory = "mcp-lifecycle"
	// Lock is the lifetime lock file. It is never removed.
	Lock = "lifetime.lock"
	// Stopping closes admission. It is a file, or a directory of an older
	// closed maintenance.
	Stopping = "stopping"
	// ResumeHeld stands while the owner takes the connector or access back and
	// the settings do not say it yet: Farol connects nothing by itself then.
	// Stopping, raised by every halt, cannot say that. An older version does not
	// read it.
	ResumeHeld = "resume-held"
	// Content is all a marker file holds; anything else is half written or
	// foreign.
	Content = "1\n"
)

var (
	ErrRoot     = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_ROOT_INVALID")
	ErrUnsafe   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_ROOT_UNSAFE")
	ErrSupport  = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_UNSUPPORTED")
	ErrLock     = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_LOCK_UNSAFE")
	ErrMember   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_UNVERIFIED")
	ErrMarker   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_MARKER_UNSAFE")
	ErrDigest   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_DIGEST_INVALID")
	ErrReused   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_DIGEST_REUSED")
	ErrPrepared = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_UNPREPARED")
	ErrRevoked  = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_REVOKED")
	ErrStop     = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED")
	ErrStopped  = failure.New(failure.Refused, "COMPUTER_MCP_PREPARATION_STOPPED")
	ErrPending  = failure.New(failure.Refused, "COMPUTER_MCP_RECONCILIATION_PENDING")
	ErrShell    = failure.New(failure.Refused, "COMPUTER_MCP_SHELL_CLEANUP_UNVERIFIED")
	// What one connection of a member is refused: a call before it joined or
	// after it left, a second join, and a departure under its own calls.
	ErrUnjoined = failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_UNJOINED")
	ErrJoined   = failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_JOINED")
	ErrBusy     = failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_BUSY")
	// A call that a standing Stop refuses, and one that a Stop overtook: the
	// second may have done its work.
	ErrStopping  = failure.New(failure.Refused, "COMPUTER_MCP_STOPPING")
	ErrOvertaken = failure.New(failure.Unknown, "COMPUTER_MCP_STOPPING")
	// ErrAbsent: this core has no launch root to admit a member to.
	ErrAbsent = failure.New(failure.Unavailable, codeFiles)

	codeFiles    = "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"
	codeDoubtful = "COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"
)

// Refused classifies a failure of an operation that wrote nothing.
// A failure that is already classified keeps its classification.
func Refused(err error) error {
	var known *failure.Error
	if err == nil || errors.As(err, &known) {
		return err
	}
	return failure.Wrap(failure.Refused, codeFiles, err)
}

// Doubtful classifies a failure after a marker may have been written or
// removed.
// It keeps the code that says what went wrong.
func Doubtful(err error) error {
	if err == nil {
		return nil
	}
	code := codeDoubtful
	var known *failure.Error
	if errors.As(err, &known) {
		code = known.Code()
	}
	return failure.Wrap(failure.Unknown, code, err)
}

var (
	digest   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	prepared = regexp.MustCompile(`^prepared-([a-f0-9]{64})$`)
	instance = regexp.MustCompile(`^active-[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
)

// Closes reports whether the marker of that name only closes admission: the
// Stop, or the revocation of one launch contract.
func Closes(name string) bool { return name == Stopping || strings.HasPrefix(name, "revoked-") }

// Stands reports whether a marker file of that name holding content stands. A
// write that was cut short, as by a full disk or a kill, left a beginning of the
// content, the empty one included.
//
//   - A cut Stop or revocation was on its way to closing admission and stands as
//     a whole one does.
//   - A cut member marker, which only an older version published, stands as the
//     history a whole one is. Whether a member lives is never read from it: a
//     member holds the shared lifetime lock before it writes its marker and for
//     as long as it lives, and member markers are read only under the exclusive
//     lock.
//   - A cut preparation admits nobody and stands for none. It can only be
//     revoked (Revocable).
func Stands(name, content string) bool {
	return content == Content || (Closes(name) || instance.MatchString(name)) && strings.HasPrefix(Content, content)
}

// Revocable reports whether a preparation's marker holding content can be
// revoked: a whole one, or the beginning that a cut write of an older version
// left, which would otherwise refuse every later start.
func Revocable(content string) bool { return strings.HasPrefix(Content, content) }

// Digest reports whether s names one launch contract.
func Digest(s string) bool { return digest.MatchString(s) }

// Prepared is the marker that admits members of one launch contract.
func Prepared(digest string) string { return "prepared-" + digest }

// Revoked is the marker that ends one launch contract for good.
func Revoked(digest string) string { return "revoked-" + digest }

// Instance is the marker of one member.
func Instance(id string) string { return "active-" + id }

// Revocations answers the markers that revoke every prepared contract among the
// entries, and the entries they revoke. An entry that only looks prepared is
// refused, after the ones before it were revoked.
func Revocations(entries []string, revoke func(prepared, revoked string) error) error {
	for _, name := range entries {
		if match := prepared.FindStringSubmatch(name); match != nil {
			if err := revoke(name, Revoked(match[1])); err != nil {
				return err
			}
		} else if strings.HasPrefix(name, "prepared-") {
			return ErrMarker
		}
	}
	return nil
}

// Members answers the member markers among the entries. A name that only looks
// like one is refused.
func Members(entries []string) ([]string, error) {
	var members []string
	for _, name := range entries {
		if !strings.HasPrefix(name, "active-") {
			continue
		}
		if !instance.MatchString(name) {
			return nil, ErrMarker
		}
		members = append(members, name)
	}
	return members, nil
}

// Settled refuses while a closed maintenance of an older version is unfinished:
// its claim stays until that maintenance, and nothing else, removes it.
func Settled(entries []string) error {
	for _, name := range entries {
		if strings.HasPrefix(name, "reconciling-") {
			return ErrPending
		}
	}
	return nil
}

// Clean refuses while a shell command of the execution fence is not proven
// over. Its preserved history does not count.
func Clean(fenced []string) error {
	for _, name := range fenced {
		if strings.HasPrefix(name, "shell-") {
			return ErrShell
		}
	}
	return nil
}

// Proven reports that no shell command of the profile was left without a proven
// end: neither a marker nor one that a fresh start set aside as history.
func Proven(fenced []string) bool {
	return !slices.ContainsFunc(fenced, func(name string) bool {
		return strings.HasPrefix(name, "shell-") || strings.HasPrefix(name, "unresolved-shell-")
	})
}

// Unverified says that the lifetime could not be claimed, for whatever reason:
// someone may live.
func Unverified(cause error) error {
	return failure.Wrap(failure.Refused, ErrMember.Code(), errors.Join(ErrMember, cause))
}
