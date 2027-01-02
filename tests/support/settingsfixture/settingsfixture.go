// Package settingsfixture gives a settings writer under test the ports that the
// test has no use for. Each double does nothing.
package settingsfixture

import (
	"context"
	"reflect"
	"time"

	kernelclock "github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/pkg/clock"
)

// Complete answers deps with a double at every port of the writer it leaves
// out. It takes the writer's Deps as they are, so that the writer's own tests
// can use it too.
func Complete[D any](deps D) D {
	doubles := map[reflect.Type]any{
		reflect.TypeFor[repoport.HeldMark]():                  mark{},
		reflect.TypeFor[capabilityport.ClaudeProjection]():    claude{},
		reflect.TypeFor[clientport.Timers]():                  timers{},
		reflect.TypeFor[repoport.DocumentHistory]():           history{},
		reflect.TypeFor[repoport.StopRestriction]():           stops{},
		reflect.TypeFor[peerport.DocumentTasks]():             tasks{},
		reflect.TypeFor[peerport.DocumentLeases]():            leases{},
		reflect.TypeFor[capabilityport.SettingsReservation](): reservation{},
		reflect.TypeFor[peerport.CodexProbe]():                probe{},
		reflect.TypeFor[clientport.CodexFiles]():              files{},
		reflect.TypeFor[capabilityport.OperationsLog]():       rows{},
		reflect.TypeFor[func() time.Time]():                   time.Now,
		// The clock of the deadlines is the real one: a wait still ends.
		reflect.TypeFor[kernelclock.Deadlines](): clock.System{},
	}
	fields := reflect.ValueOf(&deps).Elem()
	for i := range fields.NumField() {
		field := fields.Field(i)
		if double, ok := doubles[field.Type()]; ok && field.CanSet() && field.IsZero() {
			field.Set(reflect.ValueOf(double))
		}
	}
	return deps
}

// claude publishes nothing.
type claude struct{}

func (claude) Pause(context.Context, *document.Object)   {}
func (claude) Refresh(context.Context, *document.Object) {}
func (claude) Retire()                                   {}

type mark struct{}

func (mark) ReadHeld() reduction.HeldAccess      { return reduction.HeldAccess{} }
func (mark) SaveHeld(reduction.HeldAccess) error { return nil }
func (mark) DeleteHeld() error                   { return nil }

// timers never expire.
type timers struct{}

func (timers) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return nil, func() bool { return true }
}

func (timers) Ticker(time.Duration) (<-chan time.Time, func()) { return nil, func() {} }

type history struct{}

func (history) HasApproval(context.Context) (bool, error) { return false, nil }

type stops struct{}

func (stops) StopRestricted(context.Context) (bool, error) { return false, nil }

type tasks struct{}

func (tasks) Changed(context.Context, peerport.ChangedParams) (bool, error) { return false, nil }

type leases struct{}

func (leases) Acquire(context.Context) (peerport.DocumentLease, error) { return lease{}, nil }

type lease struct{}

func (lease) Verify(context.Context) bool { return true }
func (lease) Release(context.Context)     {}

// reservation is free: every hold is given.
type reservation struct{}

func (reservation) HoldSettled(context.Context) func() { return func() {} }
func (reservation) HoldChange(context.Context) func()  { return func() {} }
func (reservation) HoldPublication(context.Context) *capabilityport.HoldPublicationResult {
	return &capabilityport.HoldPublicationResult{Release: func() {}}
}
func (reservation) Changing() bool { return false }

// probe checks no Codex.
type probe struct{}

func (probe) Check(context.Context, proof.CodexPick) (*peerport.CheckResult, error) {
	return nil, &domain.CodexFailure{Code: domain.CodexFailed}
}

type files struct{}

func (files) Missing(context.Context, string) bool     { return false }
func (files) Canonical(context.Context, string) string { return "" }

type rows struct{}

func (rows) Write(context.Context, audit.Own) {}
