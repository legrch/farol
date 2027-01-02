package task

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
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
type Root struct {
	Path               string
	Device             string
	Inode              string
	GitCommonDirectory string
}
type Binding struct {
	Provider     Provider
	ProfileID    string
	HostID       string
	ProjectID    string
	WorkspaceID  string
	Project      Root
	Writer       Root
	ModelAlias   string
	Model        string
	Effort       string
	ConfigDigest string
}
type Parent struct {
	ThreadID string
	TurnID   string
}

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
type Reference struct {
	SessionID    string
	ThreadID     string
	TurnID       string
	InvocationID string
}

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

type Capabilities struct {
	Create   bool
	Continue bool
	Resume   bool
	Message  bool
	Cancel   bool
}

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
	return Capabilities{
		Create:   message,
		Continue: message && followup,
		Message:  message,
		Cancel:   interrupt,
	}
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
	admission ExecutionAdmission
	id        string
	binding   Binding
	parent    Parent
	run       Run
}

// Stored is a task as its repository keeps it.
type Stored struct {
	Admission ExecutionAdmission
	ID        string
	Binding   Binding
	Parent    Parent
	Run       Run
}

// Stored tasks must satisfy the same invariants as newly created tasks.
func Rehydrate(s Stored) (Task, error) {
	t := Task{
		admission: s.Admission,
		id:        s.ID,
		binding:   s.Binding,
		parent:    s.Parent,
		run:       s.Run,
	}
	if !t.valid() {
		return Task{}, domain.ErrInvalid
	}
	return t, nil
}

func (t Task) ID() string                    { return t.id }
func (t Task) Admission() ExecutionAdmission { return t.admission }
func (t Task) Binding() Binding              { return t.binding }
func (t Task) Parent() Parent                { return t.parent }
func (t Task) Run() Run                      { return t.run }

func (t Task) Reference() Reference       { return t.run.Reference }
func (t Task) Lifecycle() Lifecycle       { return t.run.Lifecycle }
func (t Task) Result() string             { return t.run.Result }
func (t Task) DispatchID() string         { return t.run.DispatchID }
func (t Task) CancelRequested() bool      { return t.run.CancelRequested }
func (t Task) DeliveryDispatchID() string { return t.run.DeliveryDispatchID }

func (t Task) Allows(a Action, c Capabilities) bool {
	if !c.Supports(a) || !t.run.Reference.Complete(t.binding.Provider) {
		return false
	}
	switch a {
	case Continue:
		return t.binding.Provider == Codex && t.run.CanContinue()
	case Resume:
		return t.binding.Provider == Claude && t.run.CanContinue()
	case Message, Cancel:
		return t.run.Lifecycle == Running && !t.run.CancelRequested
	}
	return false
}

// Occupies says that a worker of the task writes to the folder, or may: it runs,
// or an operation is pending without an owner release. A worker writes
// below its folder too, so a folder inside another is occupied with it.
func (t Task) Occupies(folder Root, pending string, released bool) bool {
	if released && pending != "" && t.run.Lifecycle != Running {
		return false
	}
	return overlap(t.binding.Writer.Path, folder.Path) && (pending != "" || t.run.Lifecycle == Running || t.run.Lifecycle == Unknown)
}

// Unsettled is a task that Codex may still have something to say about. pending is
// the operation of it whose outcome is not known.
func (t Task) Unsettled(pending string) bool {
	return pending != "" || t.run.Lifecycle == Running
}

// Owned reports a task of this owner that no Chat turn started.
func Owned(ownerID string, parent Parent, admission AdmissionBinding) bool {
	return parent == (Parent{}) && admission.OwnerID == ownerID
}

// RowAlone reports a refusal that concerns the folder of one row and not the
// publication that is asked for every row.
func RowAlone(err error) bool {
	return errors.Is(err, domain.ErrAgentWorkspace) || errors.Is(err, domain.ErrIdentity) || errors.Is(err, domain.ErrAgentProject)
}

// Absent answers for an ID that names no row the caller may be told of, whether
// there is one or not. A fenced journal cannot say that there is none.
func Absent(fenced bool) error {
	if fenced {
		return domain.ErrUnknown
	}
	return domain.ErrNotFound
}

// overlap says that two folders are one, or that one contains the other. Paths are
// compared by their parts and byte by byte, as a binding is: Farol does not guess
// whether a volume tells letter case apart.
func overlap(a, b string) bool {
	a, b = strings.TrimRight(a, "/")+"/", strings.TrimRight(b, "/")+"/"
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func New(id string, binding Binding, parent Parent) (Task, error) {
	if !ID(id) || !binding.Valid() || !parent.Valid() {
		return Task{}, domain.ErrInvalid
	}
	return Task{
		id:      id,
		binding: binding,
		parent:  parent,
		run:     Run{Lifecycle: Unknown},
	}, nil
}

// The journal checks links to other records and the canonical encoding.
func (t Task) valid() bool {
	if !ID(t.id) || !t.binding.Valid() || !t.parent.Valid() || !t.run.Lifecycle.Valid() || !validResult(t.run.Result) {
		return false
	}
	if !t.admission.validFor(t.id) {
		return false
	}
	if t.run.Lifecycle == Unknown || t.run.Lifecycle == Refused {
		return t.run.Reference == (Reference{}) && t.run.DispatchID == "" && t.run.Result == "" && !t.run.CancelRequested && t.run.DeliveryDispatchID == ""
	}
	return ID(t.run.DispatchID) && t.run.Reference.Complete(t.binding.Provider) && (t.run.DeliveryDispatchID == "" || t.run.DeliveryDispatchID == t.run.DispatchID && t.run.Lifecycle.Terminal())
}

// ValidFor checks a stored task against its key and whether an operation is pending.
func (t Task) ValidFor(id string, pending string) bool {
	return t.id == id && t.valid() && (pending != "" || t.closed() == t)
}
