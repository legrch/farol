package updater

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

var senderLost = errors.New("lost response")

type senderFixture struct {
	request       release.HelperRequest
	closure       updaterdomain.Closure
	events        []string
	inspect       int
	records       int
	fail          string
	changed       int
	exchangeCount int
	refuses       bool
}

func (f *senderFixture) BindClosed(_ context.Context, b []byte) (capability.ClosedProtocol, error) {
	f.events = append(f.events, "bind")
	if string(b) != "request" {
		return nil, errors.New("changed input")
	}
	return f, nil
}
func (f *senderFixture) Request(context.Context) (release.HelperRequest, error) {
	return f.request, nil
}
func (f *senderFixture) ConfirmClosed(_ context.Context, b []byte) ([]byte, error) {
	f.events = append(f.events, "confirm")
	if string(b) != "ack" || f.fail == "ack" {
		return nil, senderLost
	}
	return []byte("continue"), nil
}
func (f *senderFixture) Terminal(_ context.Context, b []byte) (updaterdomain.Outcome, error) {
	f.events = append(f.events, "terminal")
	switch string(b) {
	case "verified":
		return updaterdomain.Executed(f.request.OperationID, "verified", ""), nil
	case "other":
		return updaterdomain.Executed(strings.Repeat("2", 32), "verified", ""), nil
	case "panic":
		panic("terminal failed")
	default:
		return updaterdomain.Lost(f.request.OperationID), senderLost
	}
}
func (f *senderFixture) Refused(_ context.Context, ack []byte) (string, error) {
	if string(ack) != "ack" || !f.refuses {
		return "", senderLost
	}
	return "slot", nil
}
func (f *senderFixture) Refusal(_ context.Context, code string, b []byte) (updaterdomain.Outcome, error) {
	if code != "slot" || string(b) != "refused" {
		return updaterdomain.Lost(f.request.OperationID), senderLost
	}
	return updaterdomain.Outcome{Kind: updaterdomain.Refused, Phase: updaterdomain.RefusedPhase, Code: code, OperationID: f.request.OperationID}, nil
}
func (f *senderFixture) Inspect(_ context.Context, req release.HelperRequest, record string, child release.HelperSelfIdentity, ack bool) (updaterdomain.Closure, error) {
	f.inspect++
	f.events = append(f.events, "inspect")
	expected := []string{strings.Repeat("a", 64), strings.Repeat("c", 64), strings.Repeat("c", 64)}
	if req != f.request || f.inspect > len(expected) || record != expected[f.inspect-1] {
		return updaterdomain.Closure{}, errors.New("inspect input mismatch")
	}
	if f.inspect == 1 && (child != (release.HelperSelfIdentity{}) || ack) {
		return updaterdomain.Closure{}, errors.New("initial inspection mismatch")
	}
	if f.inspect > 1 && (child != (release.HelperSelfIdentity{PID: 42, ProcessStart: "helper-start"}) || ack != (f.inspect == 3)) {
		return updaterdomain.Closure{}, errors.New("helper inspection mismatch")
	}
	c := f.closure
	if f.changed == f.inspect {
		c.Receipt.LastQuitSHA256 = "other"
	}
	return c, nil
}
func (f *senderFixture) Record(_ context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (string, error) {
	f.records++
	f.events = append(f.events, "record")
	expected := []string{strings.Repeat("a", 64), strings.Repeat("b", 64)}
	if f.records > 2 || record != expected[f.records-1] || op.ID != f.request.OperationID || child.PID != 42 || (f.records == 1 && child.ProcessStart != "") || (f.records == 2 && child.ProcessStart != "helper-start") {
		return "", errors.New("record chain mismatch")
	}
	if f.fail == "record" {
		return "", senderLost
	}
	if f.fail == "duplicate digest" {
		return record, nil
	}
	if f.records == 1 {
		return strings.Repeat("b", 64), nil
	}
	return strings.Repeat("c", 64), nil
}
func (f *senderFixture) Exchange(ctx context.Context, request []byte, lease release.HelperIdentity, target release.Build, inspect func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error, confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) error {
	if err := inspect(ctx); err != nil {
		return err
	}
	f.exchangeCount++
	f.events = append(f.events, "launch")
	if target != release.Build(f.request.Target) || string(request) != "request" || f.request.LeaseIdentity == nil || lease != *f.request.LeaseIdentity {
		return errors.New("exchange mismatch")
	}
	helper := release.HelperSelfIdentity{PID: 42, ProcessStart: "helper-start"}
	if err := before(ctx, helper); err != nil {
		return err
	}
	f.events = append(f.events, "send")
	if f.fail == "helper" {
		helper.ProcessStart = "other"
	}
	continuation, err := confirm(ctx, helper, []byte("ack"))
	if err != nil {
		return err
	}
	if string(continuation) != "continue" {
		return errors.New("continuation mismatch")
	}
	f.events = append(f.events, "continue")
	if f.fail == "continue" {
		return senderLost
	}
	return nil
}

func newSenderFixture() *senderFixture {
	desktop := release.HelperSelfIdentity{PID: 22, ProcessStart: "desktop-start"}
	receipt := release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "start", LastQuitSHA256: "fresh", StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}
	closure := updaterdomain.Closure{Receipt: receipt, Desktop: desktop, MarkerAbsent: true, Drained: true, ProcessGone: true}
	lease := release.HelperIdentity{Device: "3", Inode: "4"}
	location := "shared"
	req := release.HelperRequest{Action: "apply", InstallLocation: &location, OperationID: strings.Repeat("1", 32), Source: release.HelperBuild{Version: "1", BuildID: "source", Digest: "source"}, Target: release.HelperBuild{Version: "2", BuildID: "target", Digest: "target"}, PID: desktop.PID, ProcessStart: desktop.ProcessStart, Predecessor: &receipt, LeaseIdentity: &lease, StagedIdentity: release.HelperIdentity{Device: "5", Inode: "6"}, StagedBirth: "birth"}
	return &senderFixture{request: req, closure: closure}
}

func claimedSession(t *testing.T, closure updaterdomain.Closure) *updaterdomain.ClosedCommand {
	t.Helper()
	c := updaterdomain.RequestClosedUpdate()
	if !c.BeginPreflight() || !c.ClaimIfVacant() || !c.BeginInspection() || !c.MaySettleLocally(updaterdomain.ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, PreviousWriterGone: true, PreviousHelperGone: true}, closure) {
		t.Fatal("could not claim profile")
	}
	return c
}

func senderSetup(t *testing.T) (*senderFixture, *updaterdomain.ClosedCommand) {
	t.Helper()
	f := newSenderFixture()
	c := claimedSession(t, f.closure)
	if !c.AdmitClosure(f.closure) {
		t.Fatal("could not admit closure")
	}
	return f, c
}

func TestSenderAlreadyClosedRequiresOriginalDesktopIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   func(*senderFixture)
		launches int
	}{
		{name: "matching identity", launches: 1},
		{name: "different pid", change: func(f *senderFixture) { f.request.PID++ }},
		{name: "different process start", change: func(f *senderFixture) { f.request.ProcessStart = "other" }},
		{name: "missing pid", change: func(f *senderFixture) { f.request.PID = 0 }},
		{name: "missing process start", change: func(f *senderFixture) { f.request.ProcessStart = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := senderSetup(t)
			if tc.change != nil {
				tc.change(f)
			}
			s := Sender{Protocols: f, Checks: f, Exchange: f}
			cmd := SendCommand{Session: c, Input: []byte("request"), Record: strings.Repeat("a", 64)}
			result, err := s.Send(context.Background(), cmd)
			if (err == nil) != (tc.launches == 1) || (result != nil) != (tc.launches == 1) || f.exchangeCount != tc.launches {
				t.Fatalf("result=%v err=%v launches=%d events=%v", result, err, f.exchangeCount, f.events)
			}
			if _, err := s.Send(context.Background(), cmd); err == nil || f.exchangeCount != tc.launches {
				t.Fatalf("replayed: err=%v launches=%d", err, f.exchangeCount)
			}
		})
	}
}

func TestSenderBindsObservationsAndRecordChain(t *testing.T) {
	f, c := senderSetup(t)
	result, err := (Sender{Protocols: f, Checks: f, Exchange: f}).Send(context.Background(), SendCommand{Session: c, Input: []byte("request"), Record: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || result.Record != strings.Repeat("c", 64) || result.Helper != (release.HelperSelfIdentity{PID: 42, ProcessStart: "helper-start"}) {
		t.Fatalf("unexpected result: %+v", result)
	}
	want := []string{"bind", "inspect", "launch", "record", "record", "inspect", "send", "confirm", "inspect", "continue"}
	if !reflect.DeepEqual(f.events, want) {
		t.Fatalf("events = %v, want %v", f.events, want)
	}
}

func TestSenderRejectsChangedProofAndNeverReplays(t *testing.T) {
	for _, tc := range []struct {
		name, fail string
		changed    int
		mutate     func(*senderFixture)
	}{
		{name: "before launch", changed: 1}, {name: "after pid", changed: 2}, {name: "after ack", changed: 3},
		{name: "wrong helper", fail: "helper"}, {name: "lost record", fail: "record"}, {name: "duplicate digest", fail: "duplicate digest"}, {name: "lost ack", fail: "ack"}, {name: "lost continue", fail: "continue"},
		{name: "desktop pid", mutate: func(f *senderFixture) { f.request.PID++ }},
		{name: "desktop start", mutate: func(f *senderFixture) { f.request.ProcessStart = "other" }},
		{name: "missing staged identity", mutate: func(f *senderFixture) { f.request.StagedIdentity = release.HelperIdentity{} }},
		{name: "missing staged birth", mutate: func(f *senderFixture) { f.request.StagedBirth = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := senderSetup(t)
			f.fail = tc.fail
			f.changed = tc.changed
			if tc.mutate != nil {
				tc.mutate(f)
			}
			copyCommand := *c
			s := Sender{Protocols: f, Checks: f, Exchange: f}
			command := SendCommand{Session: c, Input: []byte("request"), Record: strings.Repeat("a", 64)}
			if _, err := s.Send(context.Background(), command); err == nil {
				t.Fatal("expected refusal")
			}
			if (tc.changed == 1 || tc.mutate != nil) && (f.exchangeCount != 0 || f.records != 0) {
				t.Fatal("started or wrote PID before admission", f.events)
			}
			for _, event := range f.events {
				if event == "send" && (tc.changed == 1 || tc.changed == 2 || tc.fail == "record" || tc.fail == "duplicate digest" || tc.mutate != nil) {
					t.Fatalf("request sent after refusal: %v", f.events)
				}
				if event == "continue" && tc.fail != "continue" {
					t.Fatalf("continued after refusal: %v", f.events)
				}
			}
			count := f.exchangeCount
			command.Session = &copyCommand
			if _, err := s.Send(context.Background(), command); err == nil || f.exchangeCount != count {
				t.Fatalf("replayed: error=%v launches=%d before=%d", err, f.exchangeCount, count)
			}
		})
	}
}

// finishProcess and finishTarget are deterministic boundary doubles; they do not
// claim evidence about native process exit or installed filesystem state.
type finishProcess struct {
	exit      client.ClosedExit
	err       error
	panicCall bool
	calls     int
	wanted    release.HelperSelfIdentity
}

func (p *finishProcess) WaitClosed(_ context.Context, helper release.HelperSelfIdentity) (client.ClosedExit, error) {
	p.calls++
	p.wanted = helper
	if p.panicCall {
		panic("wait failed")
	}
	return p.exit, p.err
}

type finishTarget struct {
	closure   updaterdomain.Closure
	err       error
	panicCall bool
	calls     int
	op        release.Operation
	record    string
	helper    release.HelperSelfIdentity
}

func (t *finishTarget) Installed(_ context.Context, op release.Operation, record string, helper release.HelperSelfIdentity) (updaterdomain.Closure, error) {
	t.calls++
	t.op, t.record, t.helper = op, record, helper
	if t.panicCall {
		panic("measurement failed")
	}
	return t.closure, t.err
}

func TestSenderFinishOnceAndVerifyAllEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		alter                         func(*senderFixture, *finishProcess, *finishTarget)
		cancel, success, targetCalled bool
	}{
		{name: "verified", success: true, targetCalled: true},
		{name: "lost exit", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.err = senderLost }},
		{name: "wait panic", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.panicCall = true }},
		{name: "cancelled", cancel: true},
		{name: "different pid", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.exit.Helper.PID++ }},
		{name: "different process start", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.exit.Helper.ProcessStart = "other" }},
		{name: "signal", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.exit.Signal = "killed" }},
		{name: "nonzero exit", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { code := 1; p.exit.Code = &code }},
		{name: "missing exit code", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.exit.Code = nil }},
		{name: "lost terminal", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.exit.Output = []byte("lost") }},
		{name: "terminal panic", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.exit.Output = []byte("panic") }},
		{name: "different terminal operation", alter: func(_ *senderFixture, p *finishProcess, _ *finishTarget) { p.exit.Output = []byte("other") }},
		{name: "target error", targetCalled: true, alter: func(_ *senderFixture, _ *finishProcess, target *finishTarget) { target.err = senderLost }},
		{name: "target panic", targetCalled: true, alter: func(_ *senderFixture, _ *finishProcess, target *finishTarget) { target.panicCall = true }},
		{name: "changed closure", targetCalled: true, alter: func(_ *senderFixture, _ *finishProcess, target *finishTarget) {
			target.closure.Receipt.LastQuitSHA256 = "other"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := senderSetup(t)
			result, err := (Sender{Protocols: f, Checks: f, Exchange: f}).Send(context.Background(), SendCommand{Session: c, Input: []byte("request"), Record: strings.Repeat("a", 64)})
			if err != nil {
				t.Fatal(err)
			}
			zero := 0
			p := &finishProcess{exit: client.ClosedExit{Helper: result.Helper, Code: &zero, Output: []byte("verified")}}
			target := &finishTarget{closure: f.closure}
			if tc.alter != nil {
				tc.alter(f, p, target)
			}
			copyResult := *result
			ctx := context.Background()
			if tc.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err = result.Finish(ctx, p, target)
			if (err == nil) != tc.success {
				t.Fatalf("Finish error = %v, success = %v", err, tc.success)
			}
			if (target.calls != 0) != tc.targetCalled {
				t.Fatalf("target calls = %d", target.calls)
			}
			if tc.success {
				want := release.Operation{ID: f.request.OperationID, Source: release.Build(f.request.Source), Target: release.Build(f.request.Target)}
				if p.wanted != result.Helper || target.op != want || target.record != strings.Repeat("c", 64) || target.helper != result.Helper {
					t.Fatalf("wrong inputs: process=%+v target=%+v", p, target)
				}
			}
			waits, measurements := p.calls, target.calls
			if err := copyResult.Finish(context.Background(), p, target); err == nil || p.calls != waits || target.calls != measurements {
				t.Fatalf("replayed Finish: err=%v waits=%d target=%d", err, p.calls, target.calls)
			}
		})
	}
}

// transferObserver combines the same deterministic observations for both phases.
type transferObserver struct {
	*senderFixture
	*finishTarget
}

func TestTransferCompletesOnceOrConsumesRefusal(t *testing.T) {
	for _, tc := range []struct {
		name, failure string
		success       bool
	}{
		{name: "verified", success: true},
		{name: "missing process", failure: "process"},
		{name: "lost handoff", failure: "continue"},
		{name: "lost terminal", failure: "terminal"},
		{name: "lost installation", failure: "installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, session := senderSetup(t)
			observer := &transferObserver{senderFixture: f, finishTarget: &finishTarget{closure: f.closure}}
			zero := 0
			process := &finishProcess{exit: client.ClosedExit{Helper: release.HelperSelfIdentity{PID: 42, ProcessStart: "helper-start"}, Code: &zero, Output: []byte("verified")}}
			transfer := Transfer{Protocols: f, Exchange: f, Process: process}
			switch tc.failure {
			case "process":
				transfer.Process = nil
			case "continue":
				f.fail = "continue"
			case "terminal":
				process.exit.Output = []byte("lost")
			case "installed":
				observer.err = senderLost
			}
			identity, err := transfer.Complete(context.Background(), session, []byte("request"), strings.Repeat("a", 64), observer)
			if (err == nil) != tc.success {
				t.Fatalf("Complete: identity=%+v err=%v", identity, err)
			}
			if tc.success && (identity != process.exit.Helper || observer.calls != 1 || process.calls != 1) {
				t.Fatalf("unverified result: identity=%+v waits=%d observations=%d", identity, process.calls, observer.calls)
			}
			if !tc.success && identity != (release.HelperSelfIdentity{}) {
				t.Fatalf("identity returned on refusal: %+v", identity)
			}
			if tc.failure == "process" && f.exchangeCount != 0 {
				t.Fatal("launched without a process waiter")
			}
			launches, waits := f.exchangeCount, process.calls
			if _, err := transfer.Complete(context.Background(), session, []byte("request"), strings.Repeat("a", 64), observer); err == nil || f.exchangeCount != launches || process.calls != waits {
				t.Fatalf("replayed: err=%v launches=%d waits=%d", err, f.exchangeCount, process.calls)
			}
		})
	}
}

// Only the original child's own refusal, before its exchange, ends a failed
// handoff as something known. Everything else keeps the command unsettled.
func TestTransferTakesTheHelpersOwnRefusal(t *testing.T) {
	seventy, zero := 70, 0
	helper := release.HelperSelfIdentity{PID: 42, ProcessStart: "helper-start"}
	for name, exit := range map[string]client.ClosedExit{
		"refused":         {Helper: helper, Code: &seventy, Output: []byte("refused")},
		"another ack":     {Helper: helper, Code: &seventy, Output: []byte("refused")},
		"another child":   {Helper: release.HelperSelfIdentity{PID: 43, ProcessStart: "helper-start"}, Code: &seventy, Output: []byte("refused")},
		"another line":    {Helper: helper, Code: &seventy, Output: []byte("verified")},
		"successful exit": {Helper: helper, Code: &zero, Output: []byte("refused")},
		"killed":          {Helper: helper, Code: &seventy, Signal: "killed", Output: []byte("refused")},
	} {
		t.Run(name, func(t *testing.T) {
			f, session := senderSetup(t)
			f.fail, f.refuses = "ack", name != "another ack"
			process := &finishProcess{exit: exit}
			transfer := Transfer{Protocols: f, Exchange: f, Process: process}
			observer := &transferObserver{senderFixture: f, finishTarget: &finishTarget{closure: f.closure}}
			for range 2 {
				if _, err := transfer.Complete(context.Background(), session, []byte("request"), strings.Repeat("a", 64), observer); err == nil {
					t.Fatal("a refused handoff completed")
				}
			}
			wantWaits := 1
			if name == "another ack" {
				wantWaits = 0
			}
			if session.Unsettled() != (name != "refused") || f.exchangeCount != 1 || process.calls != wantWaits || observer.calls != 0 {
				t.Fatal(session.Unsettled(), f.exchangeCount, process.calls, observer.calls)
			}
		})
	}
}
