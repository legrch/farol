package task

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
)

// FilesystemRoot is an existing, canonical, private Task-only directory approved
// and measured by boot for its selected ProfileID. Device/Inode bind the opened directory, not a caller's
// path assertion. This adapter creates no parents, migrates no legacy state and
// discovers no HOME, profile, credentials, provider or installed application.
type FilesystemRoot struct {
	ProfileID     string
	Path          string
	Device, Inode uint64
}

// Filesystem implements the existing Task journal through one atomic image and
// an OS-held exclusive lease. Every task Owner for this profile must share this
// instance; direct writers are prohibited. No retry, marker removal, stale-lock
// stealing or automatic corruption recovery occurs after unknown publication.
// A retained canonical receipt remains readable while writes are fenced; missing
// IDs in that state are unknown, never proof that another dispatch is safe.
// Boot must Fence all selected Task routes before closing the journal/backend.
// Native durability/locking needs separate host acceptance; logic fakes are not
// evidence of fsync, physical ownership, crash persistence or process isolation.
type Filesystem struct {
	profile string
	mu      sync.Mutex
	storage filesystemStorage
	closed  bool
	// Set under mu and read without it, since mu is held across IO.
	fenced, unreadable atomic.Bool
}

func (j *Filesystem) Fenced() bool     { return j.fenced.Load() }
func (j *Filesystem) Unreadable() bool { return j.unreadable.Load() }

func (j *Filesystem) damaged() (*filesystemImage, error) {
	j.fenced.Store(true)
	j.unreadable.Store(true)
	return nil, task.ErrUnknown
}

var _ repo.AdmissionJournal = (*Filesystem)(nil)
var _ repo.StopJournal = (*Filesystem)(nil)

// OpenFilesystem takes one exclusive lease of the approved root. Existing
// partial publication is inspected without repair; a valid canonical image may
// be returned for retained queries with all writes fenced. Invalid/missing data
// is an error. A fresh empty directory is initialized durably before return.
func OpenFilesystem(root FilesystemRoot) (*Filesystem, error) {
	storage, err := openFilesystemStorage(root)
	if err != nil {
		return nil, err
	}
	j, err := newFilesystem(storage, root.ProfileID)
	if err != nil {
		if storage.Close() != nil {
			return nil, task.ErrUnknown
		}
		return nil, err
	}
	return j, nil
}

// OpenSelected opens the journal over a profile's already qualified Task child,
// held to the identity that qualification saw.
func OpenSelected(root profile.Root) (*Filesystem, error) {
	return OpenFilesystem(selectedRoot(root))
}

func selectedRoot(root profile.Root) FilesystemRoot {
	return FilesystemRoot{ProfileID: root.ProfileID, Path: root.Path, Device: root.Device, Inode: root.Inode}
}

// Unfinished reports a task no Chat turn started that is not seen at its end: one
// with an operation pending, or running, or of a lifecycle nobody saw. It takes
// no lease and makes nothing, so it is good only for what no harm comes of when
// it is wrong: a journal that is not there or cannot be read holds none.
func Unfinished(root profile.Root) bool {
	selected := selectedRoot(root)
	bytes, _, err := peekImage(selected)
	if err != nil {
		return false
	}
	image, err := filesystemDecode(bytes)
	return err == nil && image.ProfileID == selected.ProfileID && image.unfinished()
}

// The three answers of HandedOff.
const (
	HandedOffNone    = "none"
	HandedOffSome    = "some"
	HandedOffUnknown = "unknown"
)

// HandedOff says whether a task of Unfinished is there, for what must not go on
// over one. A journal that cannot be read, or whose last write may not have
// arrived, is unknown only where composed says that this run serves the handoff,
// or where the image shows that a task was handed off before: elsewhere the
// handoff was never used as far as anything tells, and nothing is held back for
// it. The image is enough for that, for a task is in it before any of it is sent
// to Codex. It takes no lease and makes nothing.
func HandedOff(root profile.Root, composed bool) string {
	selected := selectedRoot(root)
	bytes, unsettled, err := peekImage(selected)
	if errors.Is(err, errNoJournal) {
		return HandedOffNone
	}
	unread := HandedOffNone
	if composed {
		unread = HandedOffUnknown
	}
	if err != nil {
		return unread
	}
	image, err := filesystemDecode(bytes)
	switch {
	case err != nil || image.ProfileID != selected.ProfileID:
		return unread
	case image.unfinished():
		return HandedOffSome
	case unsettled && image.handedOff():
		return HandedOffUnknown
	case unsettled:
		return unread
	}
	return HandedOffNone
}

// errNoJournal is a root in which no journal was ever begun.
var errNoJournal = errors.New("task: no journal")

// unfinished reports a task of the handoff that is not seen at its end.
func (i *filesystemImage) unfinished() bool {
	for _, s := range i.Tasks {
		if handedOff(s.Task) && (s.Pending != "" || s.Task.Lifecycle == task.Running || s.Task.Lifecycle == task.Unknown) {
			return true
		}
	}
	return false
}

// handedOff reports that a task was ever handed off: the journal removes none.
func (i *filesystemImage) handedOff() bool {
	for _, s := range i.Tasks {
		if handedOff(s.Task) {
			return true
		}
	}
	return false
}

// handedOff reports a task that no Chat turn started.
func handedOff(t task.Task) bool {
	return t.Parent == (task.Parent{}) && t.Admission != (task.ExecutionAdmission{})
}

// The unexported storage seam supports hermetic logic/fault tests; production
// OpenFilesystem always supplies the native private-root implementation.
type filesystemStorage interface {
	Read() ([]byte, bool, error)
	Publish([]byte) error
	Close() error
}

func newFilesystem(storage filesystemStorage, profile string) (*Filesystem, error) {
	if storage == nil || !task.ID(profile) {
		return nil, task.ErrUnavailable
	}
	j := &Filesystem{storage: storage, profile: profile}
	_, err := j.load(context.Background())
	if err != nil {
		return nil, err
	}
	return j, nil
}
func (j *Filesystem) load(ctx context.Context) (*filesystemImage, error) {
	if j.closed {
		return nil, task.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bytes, uncertain, err := j.storage.Read()
	if uncertain {
		j.fenced.Store(true)
	}
	if err != nil {
		return j.damaged()
	}
	image, err := filesystemDecode(bytes)
	if err != nil || image.ProfileID != j.profile {
		return j.damaged()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return image, nil
}
func (j *Filesystem) update(ctx context.Context, change func(*filesystemImage) (bool, error)) error {
	return j.updateWithin(ctx, filesystemMaxBytes, change)
}

// updateWithin is update for a change that may leave no more than size bytes.
func (j *Filesystem) updateWithin(ctx context.Context, size int, change func(*filesystemImage) (bool, error)) error {
	image, err := j.load(ctx)
	if err != nil {
		return err
	}
	if j.fenced.Load() {
		return task.ErrUnknown
	}
	changed, err := change(image)
	if err != nil || !changed {
		return err
	}
	if image.Revision == ^uint64(0) {
		return task.ErrUnavailable
	}
	image.Revision++
	bytes, err := filesystemEncode(image)
	if err != nil {
		return err
	}
	if len(bytes) > size {
		return task.ErrFull
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := j.storage.Publish(bytes); err != nil {
		j.fenced.Store(true)
		return task.ErrUnknown
	}
	if ctx.Err() != nil {
		j.fenced.Store(true)
		return task.ErrUnknown
	}
	return nil
}
func (j *Filesystem) Lookup(ctx context.Context, id string) (*repo.Operation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !task.ID(id) {
		return nil, task.ErrInvalid
	}
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	op, found := image.Operations[id]
	if !found {
		if j.fenced.Load() {
			return nil, task.ErrUnknown
		}
		return nil, nil
	}
	out := op.operation()
	return &out, nil
}
func (j *Filesystem) Read(ctx context.Context, id string) (*repo.Snapshot, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !task.ID(id) {
		return nil, task.ErrInvalid
	}
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, found := image.Tasks[id]
	if !found {
		if j.fenced.Load() {
			return nil, task.ErrUnknown
		}
		return nil, nil
	}
	return &snapshot, nil
}

// filesystemFolderBusy refuses a second worker in a folder where one of the two is
// a handed off task, which has no parent. No Chat turn waits for such a task, and
// nobody else sees what a Chat started meanwhile: the folder is looked at in the
// same update that stores the intent. Two tasks of Chats may share a folder.
func filesystemFolderBusy(image *filesystemImage, i task.Intent) bool {
	if i.Admission == (task.AdmissionBinding{}) {
		return false
	}
	chat := i.Parent != (task.Parent{})
	for id, other := range image.Tasks {
		if chat && other.Task.Parent != (task.Parent{}) {
			continue
		}
		if id != i.TaskID && other.Task.Occupies(i.Binding.Writer, other.Pending) {
			return true
		}
	}
	return false
}
func (j *Filesystem) Admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	return j.admit(ctx, i, revision, prepared, "")
}
func (j *Filesystem) AdmitStop(ctx context.Context, i task.Intent, revision uint64, prepared task.Task, replaced string) (*repo.Admission, error) {
	if i.Action != task.Cancel || !task.ID(replaced) {
		return nil, task.ErrInvalid
	}
	return j.admit(ctx, i, revision, prepared, replaced)
}
func (j *Filesystem) admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task, replaced string) (*repo.Admission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	if op, found := image.Operations[i.OperationID]; found {
		if op.Intent != i {
			return nil, task.ErrConflict
		}
		return &repo.Admission{Operation: op.operation(), Snapshot: image.Tasks[i.TaskID]}, nil
	}
	var admitted *repo.Admission
	size, operations := filesystemBounds(i.Action)
	err = j.updateWithin(ctx, size, func(image *filesystemImage) (bool, error) {
		if !filesystemIntent(i) || prepared.ID != i.TaskID || prepared.Binding != i.Binding || prepared.Parent != i.Parent || prepared.Admission.Binding != i.Admission {
			return false, task.ErrInvalid
		}
		if op, found := image.Operations[i.OperationID]; found {
			if op.Intent != i {
				return false, task.ErrConflict
			}
			admitted = &repo.Admission{Operation: op.operation(), Snapshot: image.Tasks[i.TaskID]}
			return false, nil
		}
		if len(image.Operations) >= operations {
			return false, task.ErrFull
		}
		before, found := image.Tasks[i.TaskID]
		if before.Revision != revision {
			return false, task.ErrConflict
		}
		if replaced != "" {
			if err := filesystemReplace(image, before, replaced); err != nil {
				return false, err
			}
			before = image.Tasks[i.TaskID]
		}
		if before.Pending != "" {
			return false, task.ErrUnknown
		}
		if i.Action == task.Create {
			if found {
				return false, task.ErrConflict
			}
			if filesystemFolderBusy(image, i) {
				return false, task.ErrBusy
			}
			if len(image.Tasks) >= filesystemMaxTasks {
				return false, task.ErrFull
			}
			if revision != 0 || prepared.Reference != (task.Reference{}) || prepared.Lifecycle != task.Unknown || prepared.Result != "" || prepared.DispatchID != "" || prepared.CancelRequested || prepared.DeliveryDispatchID != "" || !filesystemAdmission(prepared.Admission, i.TaskID) || (i.Admission != (task.AdmissionBinding{}) && prepared.Admission.State != task.AdmissionActive) {
				return false, task.ErrInvalid
			}
		} else {
			if !found {
				return false, task.ErrNotFound
			}
			// The next turn of a Chat's Claude task is a resume; a handed off one has none.
			next := i.Action == task.Continue || i.Action == task.Resume && i.Parent != (task.Parent{})
			if next && filesystemFolderBusy(image, i) {
				return false, task.ErrBusy
			}
			if err := filesystemPrepare(image, before.Task, prepared, i); err != nil {
				return false, err
			}
		}
		if before.Revision == ^uint64(0) {
			return false, task.ErrUnavailable
		}
		if err := filesystemWorkflowCapacity(image, i); err != nil {
			return false, err
		}
		op := repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
		before.Task, before.Pending = prepared, i.OperationID
		before.Revision++
		image.Tasks[i.TaskID], image.Operations[i.OperationID] = before, filesystemStored(op)
		admitted = &repo.Admission{Operation: op, Snapshot: before, Claimed: true}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return admitted, nil
}
func (j *Filesystem) Progress(ctx context.Context, id string, ref task.Reference) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		op, _, err := filesystemPending(image, id)
		if err != nil {
			return false, err
		}
		if !filesystemProgress(op.Intent, ref) || !op.Lineage.Extend(ref, op.Intent.Binding.Provider) {
			return false, task.ErrIdentity
		}
		if op.Lineage == ref {
			return false, nil
		}
		op.Lineage = ref
		image.Operations[id] = op
		return true, nil
	})
}
func (j *Filesystem) Finish(ctx context.Context, id string, receipt task.Receipt, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		if err := filesystemSettle(image, id, receipt, next); err != nil {
			return false, err
		}
		snapshot := image.Tasks[next.ID]
		if snapshot.Revision == ^uint64(0) {
			return false, task.ErrUnavailable
		}
		snapshot.Revision++
		image.Tasks[next.ID] = snapshot
		return true, nil
	})
}
func (j *Filesystem) Observe(ctx context.Context, before repo.Snapshot, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		current, found := image.Tasks[before.Task.ID]
		if !found || current != before {
			return false, task.ErrConflict
		}
		if current.Pending != "" {
			return false, task.ErrUnknown
		}
		if current.Task.Lifecycle != task.Running {
			return false, task.ErrState
		}
		if !next.Lifecycle.Valid() || next.Lifecycle == task.Unknown || next.Lifecycle == task.Refused || !filesystemText(next.Result) {
			return false, task.ErrInvalid
		}
		expected := current.Task
		expected.Lifecycle, expected.Result = next.Lifecycle, next.Result
		if expected.Admission.Binding != (task.AdmissionBinding{}) && next.Lifecycle.Terminal() && expected.Admission.State != task.AdmissionRevoked {
			expected.Admission.State = task.AdmissionClosed
		}
		if next != expected {
			return false, task.ErrIdentity
		}
		if current.Revision == ^uint64(0) {
			return false, task.ErrUnavailable
		}
		current.Task, current.Revision = next, current.Revision+1
		image.Tasks[next.ID] = current
		if next.Lifecycle.Terminal() {
			op := image.Operations[next.DispatchID]
			op.Receipt.Lifecycle, op.Receipt.Result = next.Lifecycle, next.Result
			image.Operations[next.DispatchID] = op
		}
		return true, nil
	})
}
func (j *Filesystem) Invalidate(ctx context.Context, before repo.Snapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		current, found := image.Tasks[before.Task.ID]
		if !found || current != before {
			return false, task.ErrConflict
		}
		if !current.Task.Admission.Binding.Valid() {
			return false, task.ErrIdentity
		}
		if current.Revision == ^uint64(0) {
			return false, task.ErrUnavailable
		}
		current.Task.Admission.State = task.AdmissionRevoked
		current.Revision++
		image.Tasks[before.Task.ID] = current
		return true, nil
	})
}
func (j *Filesystem) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return task.ErrUnavailable
	}
	j.closed = true
	j.fenced.Store(true)
	if j.storage.Close() != nil {
		return task.ErrUnknown
	}
	return nil
}
