package task

// AdmissionBinding identifies the existing trusted Farol task admission. It
// carries no scopes, permissions or provider lineage and issues no grant.
type AdmissionBinding struct {
	Client        string `json:",omitempty"`
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     uint64
	ParticipantID string
	TurnID        string
}

func (b AdmissionBinding) Valid() bool {
	_, valid := StoredClient(b.Client)
	return valid && ID(b.OwnerID) && ID(b.SessionID) && ID(b.TaskID) && b.TaskEpoch != 0 && ID(b.ParticipantID) && ID(b.TurnID)
}

// Current is the turn of a stored admission, in this run or an earlier one.
func (b AdmissionBinding) Current() CurrentBinding {
	return CurrentBinding(b)
}
func (b AdmissionBinding) Advances(old AdmissionBinding) bool {
	return b.Valid() && b.Client == old.Client && b.OwnerID == old.OwnerID && b.SessionID == old.SessionID && b.TaskID == old.TaskID && b.ParticipantID == old.ParticipantID && b.TaskEpoch > old.TaskEpoch && b.TurnID != old.TurnID
}

type AdmissionState string

const (
	AdmissionActive  AdmissionState = "active"
	AdmissionClosed  AdmissionState = "closed"
	AdmissionRevoked AdmissionState = "revoked"
)

// ExecutionAdmission is persisted in the existing Task aggregate/journal. Only
// a new trusted launch intent can make it active; observations can only close it.
type ExecutionAdmission struct {
	Binding AdmissionBinding
	State   AdmissionState
}

// Standing is what the owner of a task's admission says of it at one moment: the
// binding that holds it and the last epoch that is closed. It is never changed
// after it was published.
type Standing struct {
	Binding     AdmissionBinding
	ClosedEpoch uint64
}

func (s AdmissionState) Valid() bool {
	return s == AdmissionActive || s == AdmissionClosed || s == AdmissionRevoked
}

// CanAdvance is checked on selection and again under the route's write lock.
func (t Task) CanAdvance(next AdmissionBinding, pending string) bool {
	return pending == "" && t.admission.State != AdmissionActive &&
		next.Advances(t.admission.Binding) && t.run.CanContinue()
}

// Following is the task as it may follow the current one.
func (t Task) Following(current Task) Task {
	// A completion after a durable stop must retain the revoked admission even
	// when its known provider receipt still reports a running task. The journal
	// refuses one that does not: this keeps its receipt from being lost for that.
	if current.admission.State == AdmissionRevoked || (current.admission.State == AdmissionClosed && t.admission.State == AdmissionActive) {
		t.admission.State = current.admission.State
	}
	return t
}

// Revoked is the task with its admission withdrawn.
func (t Task) Revoked() Task {
	t.admission.State = AdmissionRevoked
	return t
}

// AdmissionStands reports an admission that the run does not contradict: an
// active one has neither ended, nor been refused, nor been asked to stop.
func (t Task) AdmissionStands() bool {
	return t.admission.State.Valid() && !(t.admission.State == AdmissionActive && (t.run.Lifecycle.Terminal() || t.run.Lifecycle == Refused || t.run.CancelRequested))
}

func (a ExecutionAdmission) validFor(id string) bool {
	if a == (ExecutionAdmission{}) {
		return true
	}
	return a.Binding.Valid() && a.Binding.TaskID == id && a.State.Valid()
}
