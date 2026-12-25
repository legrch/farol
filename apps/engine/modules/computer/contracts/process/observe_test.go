package process

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestObserverContractWithdrawalAndUnknownNeverRetry(t *testing.T) {
	c, _, current, p, j := retainedContract(t)
	o, err := c.Observer(current, observationWorkspace{})
	if err != nil {
		t.Fatal(err)
	}
	p.child.afterRead = func() { current.withdrawn = true }
	out, err := o.Read(context.Background(), ReadRequest{Handle: "child"})
	var f *Failure
	if out != nil || !errors.As(err, &f) || f.Outcome != "refused" || f.Retry != "never" {
		t.Fatal("disclosed after withdrawal", out, err)
	}
	// Fixture recovery only, to test result uncertainty independently.
	current.withdrawn = false
	p.child.afterRead = nil
	p.child.err = &processsvc.NativeFailure{Unknown: true}
	out, err = o.Read(context.Background(), ReadRequest{Handle: "child"})
	if out != nil || !errors.As(err, &f) || f.Outcome != "outcome_unknown" || f.Retry != "never" {
		t.Fatal(out, err)
	}
	p.child.err = nil
	out, err = o.Read(context.Background(), ReadRequest{Handle: "child"})
	if err != nil || out.State != Unknown || p.spawns != 1 || j.calls != 1 || p.child.cancels != 0 {
		t.Fatal("unknown upgraded or replayed", out, err)
	}
}

func TestObserverContractRejectsCrossedOwnerAndMissingSelection(t *testing.T) {
	c, _, current, p, _ := retainedContract(t)
	current.binding.OwnerID = "foreign"
	out, err := c.Observer(current, observationWorkspace{})
	var f *Failure
	if out != nil || !errors.As(err, &f) || f.Code != "AUTHORITY_OWNER_MISMATCH" || f.Retry != "never" || p.child.reads != 0 {
		t.Fatal(out, err)
	}
	var nilContract *Contract
	if out, err := nilContract.Observer(current, observationWorkspace{}); out != nil || err == nil {
		t.Fatal("nil contract selected observer")
	}
	var nilObserver *Observer
	if out, err := nilObserver.Read(context.Background(), ReadRequest{}); out != nil || err == nil {
		t.Fatal("nil observer read")
	}
}

// Labelled pure contract doubles only. No native filesystem/child, persistence,
// provider, constructor qualification or assembled product evidence.
type connectorContractReadDouble struct {
	*observationLease
	scope processsvc.ConnectorReadScope
}

func (d *connectorContractReadDouble) ConnectorScope() processsvc.ConnectorReadScope { return d.scope }

func connectorContractDouble(t *testing.T) (*Contract, *connectorContractReadDouble, *observationPrepared, *preparationReservation) {
	t.Helper()
	// Reuse synthetic policy values, with fresh doubles for this operation.
	_, clock, values, preparedValues, _ := retainedContract(t)
	lease := &preparationLease{binding: values.binding, deadline: clock.now.Add(15 * time.Second), p: values.p.Clone(), a: values.a.Clone()}
	lease.p.Grant.Capabilities = []authority.Capability{authority.Shell}
	lease.p.Grant.Commands = authority.WorkspaceCommands
	lease.p.Grant.ExpiresAt = clock.now.Add(time.Hour)
	lease.a.Capabilities = []authority.Capability{authority.Shell}
	lease.a.Commands = authority.WorkspaceCommands
	lease.a.Workspaces[0].ShellVerified = true
	p := &observationPrepared{seal: preparedValues.seal, child: &observationChild{}}
	j := &preparationReservation{}
	host := repo.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 1}
	scope := processsvc.ConnectorReservationScope{Host: host, OwnerID: "owner", ComputerID: "computer", CallID: "original-call", ComputerGeneration: 1, Generation: 3}
	s, err := processsvc.NewForConnector("op", scope, lease, p, j, &sync.Mutex{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(context.Background(), StartRequest{"op"}); err != nil {
		t.Fatal(err)
	}
	clock.now = lease.deadline.Add(time.Millisecond)
	values.binding.SessionID = "later-session"
	values.binding.TaskID = "later-work"
	values.binding.TaskEpoch++
	values.binding.ParticipantID = "later-participant"
	values.binding.TurnID = "later-turn"
	values.p.ParticipantID = values.binding.ParticipantID
	values.p.Grant.Identity = values.binding.Identity
	values.p.Grant.AuthorityID = "later-admission"
	values.p.Grant.ExpiresAt = clock.now.Add(15 * time.Second)
	values.deadline = values.p.Grant.ExpiresAt
	host.ConnectorGeneration++
	host.RuntimeID = "later-runtime"
	return c, &connectorContractReadDouble{values, processsvc.ConnectorReadScope{Host: host, OwnerID: "owner", ComputerID: "computer", ComputerGeneration: 1}}, p, j
}

func TestConnectorObserveContractMapsOnlyHandleAndOffsets(t *testing.T) {
	c, current, p, j := connectorContractDouble(t)
	o, err := c.ConnectorObserver(current, observationWorkspace{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := o.Read(context.Background(), ReadRequest{Handle: "child", StdoutOffset: 2, StderrOffset: 4})
	if err != nil || out.State != Running || out.Handle != "child" || out.StdoutOffset != 2 || out.StdoutNext != 5 || out.StderrOffset != 4 || out.StderrNext != 7 || out.StdoutBase64 != "b3V0" || out.StderrBase64 != "ZXJy" || p.child.reads != 1 || p.spawns != 1 || j.calls != 1 || p.child.cancels != 0 {
		t.Fatal(out, err)
	}
	shape := reflect.TypeOf(o)
	if shape.NumMethod() != 1 || shape.Method(0).Name != "Read" {
		t.Fatal("connector contract exposes effects")
	}
	request := reflect.TypeOf(ReadRequest{})
	if request.NumField() != 3 || request.Field(0).Name != "Handle" || request.Field(1).Name != "StdoutOffset" || request.Field(2).Name != "StderrOffset" {
		t.Fatal("read body gained authority")
	}
	if out, err := c.Observer(current, observationWorkspace{}); out != nil || err == nil {
		t.Fatal("ordinary observer allowed connector rebind")
	}
}

func TestConnectorObserveContractRefusesLateWithdrawalAndPreservesUnknown(t *testing.T) {
	c, current, p, j := connectorContractDouble(t)
	o, err := c.ConnectorObserver(current, observationWorkspace{})
	if err != nil {
		t.Fatal(err)
	}
	p.child.afterRead = func() { current.withdrawn = true }
	out, err := o.Read(context.Background(), ReadRequest{Handle: "child"})
	var f *Failure
	if out != nil || !errors.As(err, &f) || f.Outcome != "refused" || f.Retry != "never" {
		t.Fatal(out, err)
	}
	// Fixture recovery only, to check an independent unknown-result case.
	current.withdrawn = false
	p.child.afterRead = nil
	p.child.err = &processsvc.NativeFailure{Unknown: true}
	if out, err = o.Read(context.Background(), ReadRequest{Handle: "child"}); out != nil || !errors.As(err, &f) || f.Outcome != "outcome_unknown" || f.Retry != "never" {
		t.Fatal(out, err)
	}
	p.child.err = nil
	if out, err = o.Read(context.Background(), ReadRequest{Handle: "child"}); err != nil || out.State != Unknown || p.spawns != 1 || j.calls != 1 || p.child.cancels != 0 {
		t.Fatal(out, err)
	}
}

func TestConnectorObserveContractRejectsMissingProvenanceAndForeignProfile(t *testing.T) {
	c, current, p, _ := connectorContractDouble(t)
	current.scope.Host.ProfileID = "foreign"
	if out, err := c.ConnectorObserver(current, observationWorkspace{}); out != nil || err == nil || p.child.reads != 0 {
		t.Fatal(out, err)
	}
	ordinary, _, read, _, _ := retainedContract(t)
	current.observationLease = read
	current.scope.Host.ProfileID = "profile"
	if out, err := ordinary.ConnectorObserver(current, observationWorkspace{}); out != nil || err == nil {
		t.Fatal("retrofitted original identity", out, err)
	}
	var absent *Contract
	if out, err := absent.ConnectorObserver(current, observationWorkspace{}); out != nil || err == nil {
		t.Fatal(out, err)
	}
}

func TestRetainedObservationRefusesTypedNil(t *testing.T) {
	var missing *processsvc.RetainedObserver
	out, err := NewRetainedObservation(missing)
	var f *Failure
	if out != nil || !errors.As(err, &f) || f.Code != "PROCESS_UNAVAILABLE" || f.Retry != "never" {
		t.Fatal(out, err)
	}
}

type unboundEngine struct {
	engine
	plain     *processsvc.ObserverResult
	connector *processsvc.ConnectorObserverResult
}

func (e unboundEngine) Observer(context.Context, processsvc.ObserverQuery) (*processsvc.ObserverResult, error) {
	return e.plain, nil
}

func (e unboundEngine) ConnectorObserver(context.Context, processsvc.ConnectorObserverQuery) (*processsvc.ConnectorObserverResult, error) {
	return e.connector, nil
}

func TestObserverContractRefusesAnAnswerWithoutAnObserver(t *testing.T) {
	for name, service := range map[string]unboundEngine{
		"absent": {},
		"empty":  {plain: &processsvc.ObserverResult{}, connector: &processsvc.ConnectorObserverResult{}},
	} {
		c, err := New(service)
		if err != nil {
			t.Fatal(err)
		}
		for method, construct := range map[string]func() (*Observer, error){
			"Observer":          func() (*Observer, error) { return c.Observer(nil, nil) },
			"ConnectorObserver": func() (*Observer, error) { return c.ConnectorObserver(nil, nil) },
		} {
			out, err := construct()
			var f *Failure
			if out != nil || !errors.As(err, &f) || f.Code != "PROCESS_UNAVAILABLE" {
				t.Fatal(name, method, out, err)
			}
		}
	}
}
