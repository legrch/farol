package task

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// No automatic pruning: old dispatch results and delivery acknowledgements stay
// in Operations. Reaching these explicit bounds refuses publication; accepted
// archival/capacity policy must precede any future removal of retained evidence.
const filesystemMaxBytes = 32 << 20
const filesystemMaxTasks = 1024
const filesystemMaxOperations = 8192

// What a launch and a message leave free of both bounds, for the end of what they
// start: a full journal would keep a running worker that nobody can stop.
const filesystemEndBytes = 4 << 20
const filesystemEndOperations = 64

// filesystemBounds is how far an admission of the action may fill the journal.
func filesystemBounds(action task.Action) (size, operations int) {
	if action == task.Cancel || action == task.Deliver {
		return filesystemMaxBytes, filesystemMaxOperations
	}
	return filesystemMaxBytes - filesystemEndBytes, filesystemMaxOperations - filesystemEndOperations
}

type filesystemImage struct {
	ProfileID  string
	Version    uint8
	Revision   uint64
	Tasks      map[string]repo.Snapshot
	Operations map[string]filesystemOperation
}

// filesystemOperation is repo.OperationRecord as the image stores it.
type filesystemOperation struct {
	// Missing in old records means no native reservation proof. Omit zero keeps
	// their canonical bytes and intent fingerprints unchanged.
	Reservation task.NativeReservation `json:",omitzero"`
	Events      task.EventLog          `json:",omitzero"`
	Intent      task.Intent
	Lineage     task.Reference
	Receipt     task.Receipt
	Settled     bool
	Released    task.Released `json:",omitzero"`
}

func filesystemStored(op repo.OperationRecord) filesystemOperation {
	return filesystemOperation{Reservation: op.Reservation, Events: op.Events, Intent: op.Intent, Lineage: op.Lineage, Receipt: op.Receipt, Settled: op.Settled}
}

// operation is the only way of a stored receipt out of the journal, so no reader
// can take one that is never known for a refusal.
func (o filesystemOperation) operation() repo.OperationRecord {
	return repo.OperationRecord{Reservation: o.Reservation, Events: o.Events, Intent: o.Intent, Lineage: o.Lineage, Receipt: o.Receipt.Told(), Settled: o.Settled}
}

// filesystemRecord is filesystemImage as it is written: encoding/json cannot see
// the fields of a task.
type filesystemRecord struct {
	ProfileID  string
	Version    uint8
	Revision   uint64
	Tasks      map[string]filesystemTask
	Operations map[string]filesystemOperation
}

// filesystemTask is repo.Snapshot as the record stores it.
type filesystemTask struct {
	Task     filesystemRun
	Revision uint64
	Pending  string
}

// filesystemRun is task.Stored with its run written inline.
type filesystemRun struct {
	Admission task.ExecutionAdmission
	ID        string
	Binding   task.Binding
	Parent    task.Parent
	task.Run
}

func filesystemWritten(image *filesystemImage) filesystemRecord {
	tasks := make(map[string]filesystemTask, len(image.Tasks))
	for id, s := range image.Tasks {
		t := s.Task
		tasks[id] = filesystemTask{filesystemRun{t.Admission(), t.ID(), t.Binding(), t.Parent(), t.Run()}, s.Revision, s.Pending}
	}
	return filesystemRecord{image.ProfileID, image.Version, image.Revision, tasks, image.Operations}
}

// image refuses a record without its tasks, which the image made here would not
// show, and a task that Restore refuses.
func (r filesystemRecord) image() (*filesystemImage, error) {
	if r.Tasks == nil {
		return nil, domain.ErrUnknown
	}
	tasks := make(map[string]repo.Snapshot, len(r.Tasks))
	for id, s := range r.Tasks {
		t, err := task.Restore(task.Stored{Admission: s.Task.Admission, ID: s.Task.ID, Binding: s.Task.Binding, Parent: s.Task.Parent, Run: s.Task.Run})
		if err != nil {
			return nil, domain.ErrUnknown
		}
		tasks[id] = repo.Snapshot{Task: t, Revision: s.Revision, Pending: s.Pending}
	}
	return &filesystemImage{ProfileID: r.ProfileID, Version: r.Version, Revision: r.Revision, Tasks: tasks, Operations: r.Operations}, nil
}

type filesystemEnvelope struct {
	Image  filesystemRecord
	SHA256 string
}

func filesystemEmpty(profile string) *filesystemImage {
	return &filesystemImage{ProfileID: profile, Version: 1, Tasks: map[string]repo.Snapshot{}, Operations: map[string]filesystemOperation{}}
}
func filesystemEncode(image *filesystemImage) ([]byte, error) {
	if !filesystemImageValid(image) {
		return nil, domain.ErrInvalid
	}
	record := filesystemWritten(image)
	body, err := json.Marshal(record)
	if err != nil {
		return nil, domain.ErrInvalid
	}
	out, err := json.Marshal(filesystemEnvelope{record, digest.Of(body)})
	if err != nil {
		return nil, domain.ErrInvalid
	}
	out = append(out, '\n')
	if len(out) > filesystemMaxBytes {
		return nil, domain.ErrFull
	}
	return out, nil
}
func filesystemDecode(data []byte) (*filesystemImage, error) {
	if len(data) == 0 || len(data) > filesystemMaxBytes || !utf8.Valid(data) {
		return nil, domain.ErrUnknown
	}
	var envelope filesystemEnvelope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&envelope) != nil || !digest.Valid(envelope.SHA256) {
		return nil, domain.ErrUnknown
	}
	image, err := envelope.Image.image()
	if err != nil {
		return nil, err
	}
	canonical, err := filesystemEncode(image)
	// Exact canonical bytes reject duplicate/case-aliased fields, null/missing
	// collections, trailing JSON, invalid escape rewrites and unsupported format.
	if err != nil || !bytes.Equal(canonical, data) {
		return nil, domain.ErrUnknown
	}
	return image, nil
}

func filesystemText(s string) bool {
	return s == "" || task.Text(s, 65536)
}

func filesystemAdmission(a task.ExecutionAdmission, id string) bool {
	if a == (task.ExecutionAdmission{}) {
		return true
	}
	return a.Binding.Valid() && a.Binding.TaskID == id && a.State.Valid()
}
func filesystemIntent(i task.Intent) bool {
	if !task.ID(i.OperationID) || !task.ID(i.TaskID) || !digest.Valid(i.Digest) || !i.Binding.Valid() || !i.Parent.Valid() {
		return false
	}
	if i.Admission != (task.AdmissionBinding{}) && (!i.Admission.Valid() || i.Admission.TaskID != i.TaskID) {
		return false
	}
	if i.ExactDispatchID != "" && (!task.ID(i.ExactDispatchID) || i.Action != task.Cancel && i.Action != task.Deliver) {
		return false
	}
	if i.Action == task.Create {
		return i.Expected == (task.Reference{})
	}
	if !i.Expected.Complete(i.Binding.Provider) {
		return false
	}
	return i.Action == task.Continue && i.Binding.Provider == task.Codex || i.Action == task.Resume && i.Binding.Provider == task.Claude || i.Action == task.Message || i.Action == task.Cancel || i.Action == task.Deliver
}
func filesystemProgress(i task.Intent, ref task.Reference) bool {
	if i.Action == task.Deliver || !((task.Reference{}).Extend(ref, i.Binding.Provider)) {
		return false
	}
	if i.Binding.Provider == task.Claude && (i.Action == task.Create || i.Action == task.Resume) && ref.InvocationID != "" && ref.InvocationID != i.OperationID {
		return false
	}
	if i.Action != task.Create && !i.Expected.SameSession(ref, i.Binding.Provider) {
		return false
	}
	if (i.Action == task.Message || i.Action == task.Cancel) && ref != i.Expected {
		return false
	}
	return !((i.Action == task.Continue || i.Action == task.Resume) && ref == i.Expected)
}
func filesystemReceipt(i task.Intent, lineage task.Reference, r task.Receipt) bool {
	if r.State == task.Rejected {
		return lineage == (task.Reference{}) && task.ID(r.Code) && r.Reference == (task.Reference{}) && r.Lifecycle == "" && r.Result == "" && !r.CancelRequested
	}
	if r.State != task.Known || r.Code != "" || !r.Reference.Complete(i.Binding.Provider) {
		return false
	}
	if i.Action == task.Deliver {
		return r.Reference == i.Expected && r.Lifecycle == "" && r.Result == "" && !r.CancelRequested
	}
	if !lineage.Extend(r.Reference, i.Binding.Provider) || !filesystemProgress(i, r.Reference) {
		return false
	}
	if i.Action == task.Message {
		return r.Lifecycle == task.Running && r.Result == "" && !r.CancelRequested
	}
	if i.Action == task.Cancel {
		return r.Lifecycle == task.Running && r.Result == "" && r.CancelRequested
	}
	return r.Lifecycle.Valid() && r.Lifecycle != task.Unknown && r.Lifecycle != task.Refused && filesystemText(r.Result) && !r.CancelRequested
}
func filesystemImageValid(image *filesystemImage) bool {
	if image == nil || !task.ID(image.ProfileID) || image.Version != 1 || image.Tasks == nil || image.Operations == nil || len(image.Tasks) > filesystemMaxTasks || len(image.Operations) > filesystemMaxOperations {
		return false
	}
	creates := map[string]int{}
	creation := map[string]filesystemOperation{}
	deliveries := map[string]map[task.Reference]bool{}
	for id, op := range image.Operations {
		i := op.Intent
		snapshot, found := image.Tasks[i.TaskID]
		if !found || id != i.OperationID || !filesystemIntent(i) || i.Binding.ProfileID != image.ProfileID || i.Binding != snapshot.Task.Binding() || i.Parent != snapshot.Task.Parent() {
			return false
		}
		if i.ExactDispatchID != "" {
			original, exists := image.Operations[i.ExactDispatchID]
			if !exists || original.Intent.TaskID != i.TaskID || (original.Intent.Action != task.Create && original.Intent.Action != task.Continue && original.Intent.Action != task.Resume) || !original.Settled || original.Receipt.State != task.Known || original.Receipt.Reference != i.Expected {
				return false
			}
		}
		if i.Admission == (task.AdmissionBinding{}) {
			if snapshot.Task.Admission() != (task.ExecutionAdmission{}) {
				return false
			}
		} else {
			a := snapshot.Task.Admission().Binding
			if i.Admission.OwnerID != a.OwnerID || i.Admission.SessionID != a.SessionID || i.Admission.ParticipantID != a.ParticipantID || i.Admission.TaskEpoch > a.TaskEpoch {
				return false
			}
		}
		if r := op.Released; r != (task.Released{}) && (r.At == 0 || r.At > 253402300799999 || r.Revision == 0 || r.Revision >= image.Revision ||
			i.Parent != (task.Parent{}) || i.Binding.Provider != task.Codex || !i.Admission.Valid() || (i.Action != task.Create && i.Action != task.Continue) ||
			!op.Settled && !op.Lineage.Complete(task.Codex) && !snapshot.Task.Releasable(i.Action, op.Lineage)) {
			return false
		}
		if op.Reservation != (task.NativeReservation{}) && !op.Reservation.Matches(i) {
			return false
		}
		if i.Action == task.Create {
			creates[i.TaskID]++
			creation[i.TaskID] = op
		}
		if i.Action == task.Deliver {
			if i.Parent.ThreadID == "" {
				return false
			}
			if deliveries[i.TaskID] == nil {
				deliveries[i.TaskID] = map[task.Reference]bool{}
			}
			if deliveries[i.TaskID][i.Expected] {
				return false
			}
			deliveries[i.TaskID][i.Expected] = true
		}
		ref := op.Lineage
		if op.Settled && op.Receipt.State == task.Known {
			ref = op.Receipt.Reference
		}
		if !op.Events.Valid(i.TaskID, i.OperationID, i.Binding.Provider, ref) {
			return false
		}
		if op.Lineage != (task.Reference{}) && !filesystemProgress(i, op.Lineage) {
			return false
		}
		if op.Settled {
			if !filesystemReceipt(i, op.Lineage, op.Receipt) {
				return false
			}
		} else if snapshot.Pending != id || op.Receipt != (task.Receipt{State: task.Uncertain}) {
			return false
		}
	}
	for id, snapshot := range image.Tasks {
		t := snapshot.Task
		if !task.ID(id) || id != t.ID() || creates[id] != 1 || snapshot.Revision == 0 || snapshot.Revision > image.Revision || !t.Binding().Valid() || !t.Parent().Valid() || !t.Lifecycle().Valid() || !filesystemText(t.Result()) || !filesystemAdmission(t.Admission(), id) {
			return false
		}
		if snapshot.Pending != "" {
			op, found := image.Operations[snapshot.Pending]
			if !found || op.Settled || op.Intent.TaskID != id || op.Intent.Admission != t.Admission().Binding {
				return false
			}
		}
		if t.Lifecycle() == task.Unknown || t.Lifecycle() == task.Refused {
			if t.Reference() != (task.Reference{}) || t.DispatchID() != "" || t.Result() != "" || t.CancelRequested() || t.DeliveryDispatchID() != "" {
				return false
			}
			if t.Lifecycle() == task.Unknown && (snapshot.Pending == "" || image.Operations[snapshot.Pending].Intent.Action != task.Create) {
				return false
			}
		} else {
			op, found := image.Operations[t.DispatchID()]
			run, err := op.Intent.Launch(op.Receipt)
			if !found || !op.Settled || op.Intent.TaskID != id || err != nil || run.DispatchID != t.DispatchID() || run.Reference != t.Reference() || run.Lifecycle != t.Lifecycle() {
				return false
			}
			if t.Lifecycle().Terminal() && run.Result != t.Result() {
				return false
			}
		}
		if snapshot.Pending == "" && t.Admission().State == task.AdmissionActive && (t.Lifecycle().Terminal() || t.Lifecycle() == task.Refused) {
			return false
		}
		if t.Lifecycle() == task.Refused && (snapshot.Pending != "" || !creation[id].Settled || creation[id].Receipt.State != task.Rejected) {
			return false
		}
		if t.DeliveryDispatchID() != "" {
			if t.DeliveryDispatchID() != t.DispatchID() || !t.Lifecycle().Terminal() {
				return false
			}
			found := false
			for _, op := range image.Operations {
				if op.Intent.TaskID == id && op.Intent.Action == task.Deliver && op.Intent.Expected == t.Reference() && op.Settled {
					found = true
				}
			}
			if !found {
				return false
			}
		}
	}
	return len(image.Tasks) != 0 || len(image.Operations) == 0
}
func filesystemPending(image *filesystemImage, id string) (filesystemOperation, repo.Snapshot, error) {
	if !task.ID(id) {
		return filesystemOperation{}, repo.Snapshot{}, domain.ErrInvalid
	}
	op, found := image.Operations[id]
	if !found {
		return filesystemOperation{}, repo.Snapshot{}, domain.ErrNotFound
	}
	snapshot := image.Tasks[op.Intent.TaskID]
	if op.Settled || snapshot.Pending != id {
		return filesystemOperation{}, repo.Snapshot{}, domain.ErrState
	}
	return op, snapshot, nil
}
