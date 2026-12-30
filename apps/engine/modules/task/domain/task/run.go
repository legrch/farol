package task

type Lifecycle string

const (
	Unknown     Lifecycle = "outcome_unknown"
	Running     Lifecycle = "running"
	Completed   Lifecycle = "completed"
	Failed      Lifecycle = "failed"
	Interrupted Lifecycle = "interrupted"
	NeedsInput  Lifecycle = "needs_input"
	Refused     Lifecycle = "refused"
)

func (l Lifecycle) Terminal() bool {
	return l == Completed || l == Failed || l == Interrupted || l == NeedsInput
}
func (l Lifecycle) Valid() bool { return l == Unknown || l == Running || l == Refused || l.Terminal() }

// Run belongs to its enclosing Task. DispatchID is the launch operation ID.
// The journal embeds the current run inline and retains earlier launch receipts.
type Run struct {
	Reference          Reference
	Lifecycle          Lifecycle
	Result             string
	DispatchID         string
	CancelRequested    bool
	DeliveryDispatchID string
}

func (t Run) CanContinue() bool {
	return t.Lifecycle == Completed || t.Lifecycle == Failed || t.Lifecycle == Interrupted
}

func (t Run) CanObserve(pending string) bool { return pending == "" && t.Lifecycle == Running }

func (t Task) Observe(ref Reference, state Lifecycle, result string) (Task, error) {
	if t.Lifecycle != Running || ref != t.Reference || !state.Valid() || state == Unknown || state == Refused || !validResult(result) {
		return t, ErrIdentity
	}
	t.Lifecycle, t.Result = state, result
	return t.closed(), nil
}

// Launch gives a known launch its own identity and evidence. A task keeps its
// last run until its successor has a known provider reference.
func (intent Intent) Launch(r Receipt) (Run, error) {
	if !ID(intent.OperationID) || r.State != Known || !r.Reference.Complete(intent.Binding.Provider) {
		return Run{}, ErrIdentity
	}
	switch intent.Action {
	case Create, Continue, Resume:
	default:
		return Run{}, ErrInvalid
	}
	if intent.Binding.Provider == Claude && r.Reference.InvocationID != intent.OperationID {
		return Run{}, ErrIdentity
	}
	if !r.Lifecycle.Valid() || r.Lifecycle == Unknown || r.Lifecycle == Refused || !validResult(r.Result) {
		return Run{}, ErrInvalid
	}
	if intent.Action != Create && (!intent.Expected.SameSession(r.Reference, intent.Binding.Provider) || intent.Expected == r.Reference) {
		return Run{}, ErrIdentity
	}

	return Run{Reference: r.Reference, Lifecycle: r.Lifecycle, Result: r.Result, DispatchID: intent.OperationID}, nil
}
