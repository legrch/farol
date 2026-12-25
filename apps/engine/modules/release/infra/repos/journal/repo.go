// Package journal persists the existing current-alpha journal. Native reads and
// persistence acknowledge no package acceptance, helper exit or startup grant.
package journal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"github.com/legrch/farol/pkg/trace"
	"os"
	"path/filepath"
	"strconv"
)

const filename = "journal.json"

type fileState struct {
	Device, Inode, UID, GID, Links                               uint64
	Mode                                                         uint32
	Size                                                         int64
	ModifiedSeconds, ModifiedNanos, ChangedSeconds, ChangedNanos int64
}

func (s fileState) object() fileState {
	s.Size, s.ModifiedSeconds, s.ModifiedNanos, s.ChangedSeconds, s.ChangedNanos = 0, 0, 0, 0, 0
	return s
}

func (s fileState) directoryObject() fileState {
	s = s.object()
	s.Links = 0
	return s
}

type Repo struct {
	root            *os.Root
	parent          *os.File
	ancestor        *os.File
	ancestorPath    string
	ancestorState   fileState
	path            string
	directory       fileState
	operation       release.Operation
	admission       repo.JournalAdmission
	observation     repo.HelperJournalObservationAdmission
	gate            release.StateGate
	closed, unknown bool
	closeErr        error
	// Deterministic test-only fault/race checkpoints. Production leaves nil.
	step       func(string) error
	writeChunk func(*os.File, []byte) (int, error)
	publish    func(*os.File, string, bool) error
}

var _ repo.JournalRepository = (*Repo)(nil)

// New opens an existing, canonical operation directory; it creates no directory
// or lock. Boot supplies a fixed trusted path and the same borrowed gate from
// the authoritative Release exclusion domain to every journal consumer. This
// gate serializes existing ownership; it does not create or prove authority.
// Admission must not recursively acquire that gate during its callbacks.
func New(ctx context.Context, directory string, operation release.Operation, admission repo.JournalAdmission) (*Repo, error) {
	if admission == nil {
		return nil, release.JournalInvalid
	}
	return openRepository(ctx, directory, operation, admission, nil)
}

// Only the writer constructor supplies JournalAdmission. Observation shares
// physical parsing/opening code, never a weakened writer or an exported Repo.
func openRepository(ctx context.Context, directory string, operation release.Operation, admission repo.JournalAdmission, observation repo.HelperJournalObservationAdmission) (repo *Repo, result error) {
	if ctx == nil || (admission == nil) == (observation == nil) {
		return nil, release.JournalInvalid
	}
	var gate release.StateGate
	if admission != nil {
		gate = admission.JournalGate()
	} else {
		gate = observation.JournalGate()
	}
	if gate == nil {
		return nil, release.JournalInvalid
	}
	if _, err := codec.EncodeJournal(record(release.Journal{Operation: operation, Phase: "prepared"})); err != nil {
		return nil, err
	}
	gate.Lock()
	defer gate.Unlock()
	if ctx.Err() != nil {
		return nil, release.JournalCancelled
	}
	if admission != nil && admission.JournalUnknown(operation) || observation != nil && observation.JournalUnknown(operation) {
		return nil, release.JournalUnknown
	}
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory || filepath.Base(directory) != operation.ID {
		return nil, release.JournalPathInvalid
	}
	canonical, err := filepath.EvalSymlinks(directory)
	if err != nil || canonical != directory {
		return nil, release.JournalPathInvalid
	}
	named, err := os.Lstat(directory)
	if err != nil {
		return nil, release.JournalUnavailable
	}
	before, ok := metadata(named)
	if !ok || !privateDirectory(named, before) {
		return nil, release.JournalPathInvalid
	}
	anchorPath := filepath.Dir(directory)
	anchorInfo, err := os.Lstat(anchorPath)
	if err != nil {
		return nil, release.JournalUnavailable
	}
	anchorState, ok := metadata(anchorInfo)
	if !ok || !privateDirectory(anchorInfo, anchorState) {
		return nil, release.JournalPathInvalid
	}
	ancestor, err := os.OpenFile(anchorPath, directoryFlags(), 0)
	if err != nil {
		return nil, release.JournalUnavailable
	}
	owned := false
	defer func() {
		if !owned {
			if err := ancestor.Close(); err != nil {
				result = journalFailure(release.JournalUnavailable, result, err)
				if admission != nil {
					admission.RetainJournalUnknown(operation)
				} else {
					observation.RetainJournalUnknown(operation)
				}
			}
		}
	}()
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, release.JournalUnavailable
	}
	parent, err := root.OpenFile(".", directoryFlags(), 0)
	if err != nil {
		cleanup := root.Close()
		if cleanup != nil {
			if admission != nil {
				admission.RetainJournalUnknown(operation)
			} else {
				observation.RetainJournalUnknown(operation)
			}
		}
		return nil, journalFailure(release.JournalUnavailable, err, cleanup)
	}
	r := &Repo{root: root, parent: parent, path: directory, directory: before.directoryObject(), operation: operation, admission: admission, observation: observation, gate: gate, ancestor: ancestor, ancestorPath: anchorPath, ancestorState: anchorState.directoryObject()}
	if err := r.checkDirectory(); err != nil {
		a, b := parent.Close(), root.Close()
		if a != nil || b != nil {
			r.retainUnknown()
		}
		return nil, journalFailure(release.JournalChanged, err, a, b)
	}
	verify := func() error {
		if admission != nil {
			return admission.ReverifyJournal(ctx, operation, r.identity())
		}
		return observation.ReverifyHelperJournalObservation(ctx, operation, r.identity())
	}
	if err := verify(); err != nil {
		r.retainUnknown()
		return nil, journalFailure(release.JournalUnproven, err, parent.Close(), root.Close())
	}
	if ctx.Err() != nil {
		a, b := parent.Close(), root.Close()
		if a != nil || b != nil {
			r.retainUnknown()
		}
		return nil, journalFailure(release.JournalCancelled, a, b)
	}
	owned = true
	return r, nil
}

func (r *Repo) identity() release.JournalDirectory {
	return release.JournalDirectory{Device: strconv.FormatUint(r.directory.Device, 10), Inode: strconv.FormatUint(r.directory.Inode, 10), ParentDevice: strconv.FormatUint(r.ancestorState.Device, 10), ParentInode: strconv.FormatUint(r.ancestorState.Inode, 10)}
}

func privateDirectory(info os.FileInfo, state fileState) bool {
	return info.IsDir() && state.UID == uint64(os.Geteuid()) && info.Mode().Perm()&0o077 == 0 &&
		info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

func privateFile(info os.FileInfo, state fileState) bool {
	return info.Mode().IsRegular() && state.UID == uint64(os.Geteuid()) && state.Links == 1 &&
		info.Mode().Perm()&0o077 == 0 && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0 &&
		state.Size >= 0 && state.Size <= codec.MaxRecordBytes
}

func (r *Repo) checkDirectory() error {
	canonical, err := filepath.EvalSymlinks(r.path)
	if err != nil || canonical != r.path {
		return release.JournalChanged
	}
	anchorNamed, err := os.Lstat(r.ancestorPath)
	if err != nil {
		return release.JournalChanged
	}
	anchorHeld, err := r.ancestor.Stat()
	if err != nil {
		return release.JournalChanged
	}
	for _, info := range []os.FileInfo{anchorNamed, anchorHeld} {
		state, ok := metadata(info)
		if !ok || !privateDirectory(info, state) || state.directoryObject() != r.ancestorState {
			return release.JournalChanged
		}
	}
	named, err := os.Lstat(r.path)
	if err != nil {
		return release.JournalChanged
	}
	held, err := r.parent.Stat()
	if err != nil {
		return release.JournalChanged
	}
	rootInfo, err := r.root.Lstat(".")
	if err != nil {
		return release.JournalChanged
	}
	for _, info := range []os.FileInfo{named, held, rootInfo} {
		state, ok := metadata(info)
		if !ok || !privateDirectory(info, state) || state.directoryObject() != r.directory {
			return release.JournalChanged
		}
	}
	return nil
}

func (r *Repo) checkpoint(point string) error {
	trace.Step("journal-" + point)
	if r.step == nil {
		return nil
	}
	return r.step(point)
}

func (r *Repo) retainUnknown() error {
	r.unknown = true
	if r.admission != nil {
		r.admission.RetainJournalUnknown(r.operation)
	} else {
		r.observation.RetainJournalUnknown(r.operation)
	}
	return release.JournalUnknown
}

func (r *Repo) Close() error {
	r.gate.Lock()
	defer r.gate.Unlock()
	return r.closeLocked()
}

// closeLocked retires the scope and joins actual owned descriptor cleanup.
// The caller retains the same gate through any completion-state publication.
func (r *Repo) closeLocked() error {
	if r.closed {
		return r.closeErr
	}
	r.closed = true
	a, b, c := r.parent.Close(), r.root.Close(), r.ancestor.Close()
	if a != nil || b != nil || c != nil {
		r.retainUnknown()
		r.closeErr = journalFailure(release.JournalUnavailable, a, b, c)
	}
	return r.closeErr
}

func record(value release.Journal) codec.Journal {
	mapBuild := func(b release.Build) codec.Build {
		return codec.Build{Digest: b.Digest, Version: b.Version, BuildID: b.BuildID}
	}
	return codec.Journal{Schema: "farol.installed-update-journal/1", Operation: codec.Operation{ID: value.Operation.ID, Source: mapBuild(value.Operation.Source), Target: mapBuild(value.Operation.Target)}, Phase: value.Phase, Note: value.Note}
}

func (r *Repo) revision(state *fileState, data []byte) string {
	directory := r.directory
	h := sha256.New()
	bound, _ := codec.EncodeJournal(record(release.Journal{Operation: r.operation, Phase: "prepared"}))
	h.Write(bound)
	h.Write([]byte(strconv.FormatUint(r.ancestorState.Device, 10) + "\n" + strconv.FormatUint(r.ancestorState.Inode, 10) + "\n"))
	// All fields have fixed numeric encodings or bounded encoded journal bytes.
	if state == nil {
		h.Write([]byte("absent\n"))
	} else {
		h.Write([]byte("present\n"))
		h.Write([]byte(strconv.FormatUint(state.Device, 10) + "\n" + strconv.FormatUint(state.Inode, 10) + "\n" +
			strconv.FormatUint(state.UID, 10) + "\n" + strconv.FormatUint(state.GID, 10) + "\n" + strconv.FormatUint(state.Links, 10) + "\n" +
			strconv.FormatUint(uint64(state.Mode), 10) + "\n" + strconv.FormatInt(state.Size, 10) + "\n" +
			strconv.FormatInt(state.ModifiedSeconds, 10) + "\n" + strconv.FormatInt(state.ModifiedNanos, 10) + "\n" +
			strconv.FormatInt(state.ChangedSeconds, 10) + "\n" + strconv.FormatInt(state.ChangedNanos, 10) + "\n"))
	}
	h.Write([]byte(strconv.FormatUint(directory.Device, 10) + "\n" + strconv.FormatUint(directory.Inode, 10) + "\n" + strconv.FormatUint(directory.UID, 10) + "\n" + strconv.FormatUint(directory.GID, 10) + "\n" + strconv.FormatUint(uint64(directory.Mode), 10) + "\n"))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}
