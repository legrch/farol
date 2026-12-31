package task

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

type Provider string

const (
	Codex  Provider = "codex"
	Claude Provider = "claude"
)

type Action string

const (
	Create   Action = "create"
	Continue Action = "continue"
	Resume   Action = "resume"
	Message  Action = "message"
	Cancel   Action = "cancel"
	Deliver  Action = "deliver"
)

// Physical identities are measured by the authority adapter, never inferred here.
type Root struct{ Path, Device, Inode, GitCommonDirectory string }
type Binding struct {
	Provider                                  Provider
	ProfileID, HostID, ProjectID, WorkspaceID string
	Project, Writer                           Root
	ModelAlias, Model, Effort, ConfigDigest   string
}
type Parent struct{ ThreadID, TurnID string }

func (p Parent) Valid() bool {
	return (p.ThreadID == "" && p.TurnID == "") || (ID(p.ThreadID) && ID(p.TurnID))
}
func (b Binding) Valid() bool {
	return (b.Provider == Codex || b.Provider == Claude) && ID(b.ProfileID) && ID(b.HostID) && ID(b.ProjectID) && ID(b.WorkspaceID) &&
		root(b.Project) && root(b.Writer) && b.Project.GitCommonDirectory == b.Writer.GitCommonDirectory &&
		ID(b.ModelAlias) && ID(b.Model) && (b.Effort == "" || ID(b.Effort)) && ID(b.ConfigDigest)
}

// Same compares what the owner bound: a folder is its path. Device and inode are
// diagnostic, since a reboot may renumber the volume.
func (b Binding) Same(other Binding) bool {
	other.Project.Device, other.Project.Inode = b.Project.Device, b.Project.Inode
	other.Writer.Device, other.Writer.Inode = b.Writer.Device, b.Writer.Inode
	return b == other
}
func root(r Root) bool {
	return Text(r.Path, 4096) && Text(r.Device, 64) && Text(r.Inode, 64) && Text(r.GitCommonDirectory, 4096)
}

func ID(s string) bool {
	return Text(s, 128) && !strings.ContainsAny(s, "\r\n\t")
}

func Text(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// InvocationID is Farol-owned Claude process identity, not a provider turn ID.
type Reference struct{ SessionID, ThreadID, TurnID, InvocationID string }

func (r Reference) Complete(p Provider) bool {
	if p == Codex {
		return r.SessionID == "" && r.InvocationID == "" && ID(r.ThreadID) && ID(r.TurnID)
	}
	return p == Claude && ID(r.SessionID) && r.ThreadID == "" && r.TurnID == "" && ID(r.InvocationID)
}
func (r Reference) SameSession(other Reference, p Provider) bool {
	if p == Codex {
		return r.ThreadID != "" && r.ThreadID == other.ThreadID && r.SessionID == "" && other.SessionID == ""
	}
	return p == Claude && r.SessionID != "" && r.SessionID == other.SessionID && r.ThreadID == "" && other.ThreadID == ""
}

// Progress binds only matching prefixes. It is not terminal proof.
func (r Reference) Extend(next Reference, p Provider) bool {
	if p == Codex && (next.SessionID != "" || next.InvocationID != "" || next.ThreadID == "" || !ID(next.ThreadID) || (next.TurnID != "" && !ID(next.TurnID))) {
		return false
	}
	if p == Claude && (next.ThreadID != "" || next.TurnID != "" || !ID(next.SessionID) || (next.InvocationID != "" && !ID(next.InvocationID))) {
		return false
	}
	return (r.SessionID == "" || r.SessionID == next.SessionID) && (r.ThreadID == "" || r.ThreadID == next.ThreadID) && (r.TurnID == "" || r.TurnID == next.TurnID) && (r.InvocationID == "" || r.InvocationID == next.InvocationID)
}

type Capabilities struct{ Create, Continue, Resume, Message, Cancel bool }

func (c Capabilities) Supports(a Action) bool {
	switch a {
	case Create:
		return c.Create
	case Continue:
		return c.Continue
	case Resume:
		return c.Resume
	case Message:
		return c.Message
	case Cancel:
		return c.Cancel
	}
	return false
}

// Proven are the actions that the proofs of a program allow. A start and a
// message need the proof that Codex gives back the ID it was sent with, or a lost
// answer could not be found again; a follow-up needs its own beside that one, and
// a stop its own.
func Proven(message, followup, interrupt bool) Capabilities {
	return Capabilities{Create: message, Continue: message && followup, Message: message, Cancel: interrupt}
}

// Granted are the granted actions: none without the right to control.
func (c Capabilities) Granted(control bool) Capabilities {
	if !control {
		return Capabilities{}
	}
	return c
}

// Task is the journal record. An Operation takes a checked copy before applying an effect.
type Task struct {
	Admission ExecutionAdmission
	ID        string
	Binding   Binding
	Parent    Parent
	Run
}

func (t Task) Allows(a Action, c Capabilities) bool {
	if !c.Supports(a) || !t.Reference.Complete(t.Binding.Provider) {
		return false
	}
	switch a {
	case Continue:
		return t.Binding.Provider == Codex && t.CanContinue()
	case Resume:
		return t.Binding.Provider == Claude && t.CanContinue()
	case Message, Cancel:
		return t.Lifecycle == Running && !t.CancelRequested
	}
	return false
}

// Occupies says that a worker of the task writes to the folder, or may: it runs,
// or an operation is pending without an owner release. A worker writes
// below its folder too, so a folder inside another is occupied with it.
func (t Task) Occupies(folder Root, pending string, released bool) bool {
	if released && pending != "" && t.Lifecycle != Running {
		return false
	}
	return overlap(t.Binding.Writer.Path, folder.Path) && (pending != "" || t.Lifecycle == Running || t.Lifecycle == Unknown)
}

// Unsettled is a task that Codex may still have something to say about. pending is
// the operation of it whose outcome is not known.
func (t Task) Unsettled(pending string) bool {
	return pending != "" || t.Lifecycle == Running
}

// Owned reports a task of this owner that no Chat turn started.
func Owned(ownerID string, parent Parent, admission AdmissionBinding) bool {
	return parent == (Parent{}) && admission.OwnerID == ownerID
}

// RowAlone reports a refusal that concerns the folder of one row and not the
// publication that is asked for every row.
func RowAlone(err error) bool {
	return errors.Is(err, ErrAgentWorkspace) || errors.Is(err, ErrIdentity) || errors.Is(err, ErrAgentProject)
}

// Absent answers for an ID that names no row the caller may be told of, whether
// there is one or not. A fenced journal cannot say that there is none.
func Absent(fenced bool) error {
	if fenced {
		return ErrUnknown
	}
	return ErrNotFound
}

// overlap says that two folders are one, or that one contains the other. Paths are
// compared by their parts and byte by byte, as a binding is: Farol does not guess
// whether a volume tells letter case apart.
func overlap(a, b string) bool {
	a, b = strings.TrimRight(a, "/")+"/", strings.TrimRight(b, "/")+"/"
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

var ErrInvalid = errors.New("TASK_INVALID")
var ErrConflict = errors.New("TASK_OPERATION_CONFLICT")
var ErrUnavailable = errors.New("TASK_UNAVAILABLE")

// ErrFull refuses an intent that the journal has no room for: nothing was stored or
// sent. It is told as ErrUnavailable.
var ErrFull = fmt.Errorf("the task journal has no room: %w", ErrUnavailable)

// ErrBusy refuses a second worker in a folder that a task occupies, or in one inside or
// around it.
var ErrBusy = errors.New("TASK_PROJECT_BUSY")
var ErrUnsupported = errors.New("TASK_CAPABILITY_UNAVAILABLE")
var ErrUnknown = errors.New("TASK_OUTCOME_UNKNOWN")
var ErrNotFound = errors.New("TASK_NOT_FOUND")
var ErrState = errors.New("TASK_STATE_REFUSED")
var ErrIdentity = errors.New("TASK_IDENTITY_MISMATCH")

// ErrRevision refuses a create for another revision than the folder is at.
var ErrRevision = errors.New("TASK_REVISION_CHANGED")

// ErrDispatch refuses a change of another turn than the task is at.
var ErrDispatch = errors.New("TASK_DISPATCH_CHANGED")

// ErrAgentProject refuses a folder that is no repository an agent may work in,
// ErrAgentModel a policy or a model list that names no model for one.
var ErrAgentProject = errors.New("TASK_AGENT_PROJECT_UNAVAILABLE")
var ErrAgentModel = errors.New("TASK_AGENT_MODEL_UNAVAILABLE")

// ErrProjectChanged refuses a create for a project that is not listed any more.
var ErrProjectChanged = errors.New("TASK_AGENT_PROJECT_CHANGED")

// ErrFullAccess refuses agent work without full command access, ErrAgentWorkspace
// where no approved folder is fit for it.
var ErrFullAccess = errors.New("TASK_FULL_ACCESS_REQUIRED")
var ErrAgentWorkspace = errors.New("TASK_AGENT_WORKSPACE_UNAVAILABLE")

func New(id string, binding Binding, parent Parent) (Task, error) {
	if !ID(id) || !binding.Valid() || !parent.Valid() {
		return Task{}, ErrInvalid
	}
	return Task{ID: id, Binding: binding, Parent: parent, Run: Run{Lifecycle: Unknown}}, nil
}

// The journal checks links to other records and the canonical encoding.
func (t Task) valid() bool {
	if !ID(t.ID) || !t.Binding.Valid() || !t.Parent.Valid() || !t.Lifecycle.Valid() || !validResult(t.Result) {
		return false
	}
	if a := t.Admission; a != (ExecutionAdmission{}) && (!a.Binding.Valid() || a.Binding.TaskID != t.ID || !a.State.Valid()) {
		return false
	}
	if t.Lifecycle == Unknown || t.Lifecycle == Refused {
		return t.Reference == (Reference{}) && t.DispatchID == "" && t.Result == "" && !t.CancelRequested && t.DeliveryDispatchID == ""
	}
	return ID(t.DispatchID) && t.Reference.Complete(t.Binding.Provider) && (t.DeliveryDispatchID == "" || t.DeliveryDispatchID == t.DispatchID && t.Lifecycle.Terminal())
}
