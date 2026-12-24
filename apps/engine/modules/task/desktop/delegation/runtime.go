package delegation

import (
	"context"
	"errors"
	"reflect"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/binding"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	admissionct "github.com/legrch/farol/apps/engine/modules/task/contracts/admission"
	controlct "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/contracts/observation"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Refused says that a composition failure is a plain refusal, so that nothing of
// it is left in doubt. Whoever composes over this package asks it by that name
// without importing it.
func (e *Failure) Refused() bool { return e.Code != "TASK_RUNTIME_OUTCOME_UNKNOWN" }

// RuntimeFailure is the composition refusal of a Task error.
func RuntimeFailure(err error) error {
	code := "TASK_RUNTIME_UNAVAILABLE"
	switch {
	case errors.Is(err, task.ErrInvalid):
		code = "TASK_RUNTIME_INPUT_INVALID"
	case errors.Is(err, task.ErrIdentity):
		code = "TASK_RUNTIME_IDENTITY_MISMATCH"
	case errors.Is(err, task.ErrUnknown):
		code = "TASK_RUNTIME_OUTCOME_UNKNOWN"
	case errors.Is(err, task.ErrUnsupported):
		code = "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"
	}
	return &Failure{code}
}

// Refuse is the composition refusal of a public code.
func Refuse(code string) error { return &Failure{code} }

// Chosen keeps the port composition chose, a typed nil included, and builds the
// default only when none was given: an invalid port is not a request for
// another owner.
func Chosen[T any](explicit T, build func() (T, error)) (T, error) {
	if any(explicit) == nil {
		return build()
	}
	return explicit, nil
}

// Missing reports an absent port, including a typed nil inside an interface.
func Missing(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return r.IsNil()
	}
	return false
}

func admissionScope(b task.CurrentBinding) task.AdmissionBinding {
	return task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
}

// CheckRuntime refuses a turn without its owning route, exact selection or
// authority, before any provider is built.
func CheckRuntime(route repo.SelectedJournal, selected task.Binding, authority peer.Authority) error {
	if Missing(route) {
		return &Failure{"TASK_RUNTIME_OWNER_UNAVAILABLE"}
	}
	if !admissionScope(route.Selection()).Valid() || !selected.Valid() {
		return &Failure{"TASK_RUNTIME_INPUT_INVALID"}
	}
	if Missing(authority) {
		return &Failure{"TASK_RUNTIME_AUTHORITY_UNAVAILABLE"}
	}
	return nil
}

// CheckSelection holds a deferred invocation to the turn's own binding and
// admission scope.
func CheckSelection(route repo.SelectedJournal, selected, invocation task.Binding, scope task.AdmissionBinding) error {
	if invocation != selected || scope != admissionScope(route.Selection()) {
		return &Failure{"TASK_RUNTIME_IDENTITY_MISMATCH"}
	}
	return nil
}

// CheckHost refuses a deferred native host with any prerequisite absent.
func CheckHost(prerequisites ...any) error {
	for _, v := range prerequisites {
		if Missing(v) {
			return &Failure{"TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE"}
		}
	}
	return nil
}

// Host is the deferred native host of one trusted composition, as a selected
// Claude invocation composes it: S is that invocation and R the process
// reservation port of its executor. None of its values is a request or a
// positive native grant, and the receiver is a copy, so composing never rewrites
// them.
type Host[S, R any] struct {
	// Reservations is composition's explicit port. Nil selects the durable one of
	// the turn's route.
	Reservations R
	Durable      func(repo.SelectedReservation) (R, error)
	// Prerequisites are the other native prerequisites.
	Prerequisites []any
	// Compose builds the lazy provider once nothing is absent.
	Compose func(S, string, R) (client.Provider, error)
}

// Provider selects the reservation, refuses an incomplete host and composes the
// deferred provider, in that order.
func (h Host[S, R]) Provider(selected S, operation string, route repo.SelectedJournal) (client.Provider, error) {
	journal, _ := route.(repo.SelectedReservation)
	reservations, err := Chosen(h.Reservations, func() (R, error) { return h.Durable(journal) })
	if err != nil {
		return nil, err
	}
	if err := CheckHost(append([]any{reservations}, h.Prerequisites...)...); err != nil {
		return nil, err
	}
	provider, err := h.Compose(selected, operation, reservations)
	if err != nil {
		return nil, RuntimeFailure(err)
	}
	return provider, nil
}

// Inputs is trusted Root composition of one turn, never a wire request. Route
// belongs to the ONE existing qualified Task Owner/journal lifetime. Codex is
// the existing concrete selected connection; Claude captures one deferred
// operation. Construction neither connects nor issues admission. Native
// capability qualification and retirement remain separate.
type Inputs struct {
	Route     repo.SelectedJournal
	Binding   task.Binding
	Authority peer.Authority
	Delivery  peer.Delivery
	Codex     Codex
	Claude    Claude
}

// Codex records execution events: a provider that hides them is not accepted.
type Codex interface {
	client.Provider
	client.ObservedProvider
}

// Claude is one selected invocation and what composition holds to run it. A
// typed nil is no selection.
type Claude interface {
	// Selected names the invocation's binding and admission scope.
	Selected() (task.Binding, task.AdmissionBinding)
	// Check parses the invocation before either host is considered.
	Check() error
	// Held returns the native host and the already selected process contract.
	// Either may be absent.
	Held() (native, contract any)
	// Native composes the deferred provider over the native host on this route.
	Native(repo.SelectedJournal) (client.Provider, error)
	// Preselect validates the already selected contract against the invocation.
	Preselect() error
}

// Open composes the runtime over the provider the turn's binding names. A
// binding never switches to another executor.
func Open(in Inputs, fingerprint client.Fingerprint, progress client.ProgressFactory) (*Runtime, error) {
	if err := CheckRuntime(in.Route, in.Binding, in.Authority); err != nil {
		return nil, err
	}
	provider, err := selectedProvider(in)
	if err != nil {
		return nil, err
	}
	return Compose(Composition{Route: in.Route, Binding: in.Binding, Authority: in.Authority, Delivery: in.Delivery, Provider: provider, Fingerprint: fingerprint, Progress: progress})
}

func selectedProvider(in Inputs) (client.Provider, error) {
	switch in.Binding.Provider {
	case task.Codex:
		if Missing(in.Codex) {
			return nil, &Failure{"TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE"}
		}
		// The concrete Client keeps its ObservedProvider implementation and
		// owning lifetime. Root closes it; this per-turn facade does not.
		return in.Codex, nil
	case task.Claude:
		return claudeProvider(in)
	default:
		return nil, &Failure{"TASK_RUNTIME_INPUT_INVALID"}
	}
}

func claudeProvider(in Inputs) (client.Provider, error) {
	if Missing(in.Claude) {
		return nil, &Failure{"TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE"}
	}
	selected, scope := in.Claude.Selected()
	if err := CheckSelection(in.Route, in.Binding, selected, scope); err != nil {
		return nil, err
	}
	if err := in.Claude.Check(); err != nil {
		return nil, RuntimeFailure(err)
	}
	native, contract := in.Claude.Held()
	if !Missing(native) {
		return in.Claude.Native(in.Route)
	}
	if Missing(contract) {
		return nil, &Failure{"TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE"}
	}
	if err := in.Claude.Preselect(); err != nil {
		return nil, RuntimeFailure(err)
	}
	// A preselected contract cannot supply the missing deferred native
	// composition or its qualification. Neither authority nor a Host is
	// inferred from a Prepare echo.
	return nil, &Failure{"TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE"}
}

// Composition is what trusted composition chose to build one turn's runtime.
// Route is the ONE existing qualified journal route: Task state and current
// admission are the same object.
type Composition struct {
	Route       repo.SelectedJournal
	Binding     task.Binding
	Authority   peer.Authority
	Delivery    peer.Delivery
	Provider    client.Provider
	Fingerprint client.Fingerprint
	Progress    client.ProgressFactory
}

// Runtime is one turn's contracts over one owned Task service.
type Runtime struct {
	service     *tasksvc.Service
	control     *controlct.Contract
	observation *observationct.Contract
	admission   *admissionct.Contract
}

// Compose performs only source composition. It never opens storage, resolves
// settings, probes a provider, prepares or spawns a process or changes
// admission; the service and route own every later effect and reconnect.
func Compose(in Composition) (*Runtime, error) {
	if err := CheckRuntime(in.Route, in.Binding, in.Authority); err != nil {
		return nil, err
	}
	if Missing(in.Provider) {
		return nil, &Failure{"TASK_RUNTIME_PROVIDER_UNAVAILABLE"}
	}
	delivery := in.Delivery
	if Missing(delivery) {
		delivery = nil
	}
	providers := map[task.Provider]client.Provider{in.Binding.Provider: budget.New(time.Now, context.WithDeadline).Provider(in.Provider)}
	service, err := tasksvc.NewOwned(in.Route, binding.Pin(in.Binding, in.Authority), providers, delivery, in.Fingerprint, in.Progress)
	if err != nil {
		return nil, RuntimeFailure(err)
	}
	controller, err := admissioncap.New(in.Route, in.Route.Selection())
	if err != nil {
		return nil, RuntimeFailure(err)
	}
	control, err := controlct.New(service)
	if err != nil {
		return nil, RuntimeFailure(err)
	}
	observation, err := observationct.New(service)
	if err != nil {
		return nil, RuntimeFailure(err)
	}
	return &Runtime{service: service, control: control, observation: observation, admission: admissionct.New(controller)}, nil
}

// Service is the owned Task service behind the contracts, for trusted
// composition that recomposes a facade over the same owner.
func (r *Runtime) Service() *tasksvc.Service {
	if r == nil {
		return nil
	}
	return r.service
}
func (r *Runtime) Control() *controlct.Contract {
	if r == nil {
		return nil
	}
	return r.control
}
func (r *Runtime) Observation() *observationct.Contract {
	if r == nil {
		return nil
	}
	return r.observation
}
func (r *Runtime) Admission() *admissionct.Contract {
	if r == nil {
		return nil
	}
	return r.admission
}
