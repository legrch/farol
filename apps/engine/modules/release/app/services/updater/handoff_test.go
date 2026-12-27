package updater

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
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
func (f *senderFixture) Exchange(ctx context.Context, request []byte, lease release.HelperIdentity, inspect func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error, confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) error {
	if err := inspect(ctx); err != nil {
		return err
	}
	f.exchangeCount++
	f.events = append(f.events, "launch")
	if string(request) != "request" || f.request.LeaseIdentity == nil || lease != *f.request.LeaseIdentity {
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

func senderSetup(t *testing.T) (*senderFixture, *updaterdomain.ClosedCommand) {
	t.Helper()
	desktop := release.HelperSelfIdentity{PID: 22, ProcessStart: "desktop-start"}
	receipt := release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "start", LastQuitSHA256: "fresh", StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}
	closure := updaterdomain.Closure{Receipt: receipt, Desktop: desktop, MarkerAbsent: true, Drained: true, ProcessGone: true}
	lease := release.HelperIdentity{Device: "3", Inode: "4"}
	location := "shared"
	req := release.HelperRequest{Action: "apply", InstallLocation: &location, OperationID: strings.Repeat("1", 32), Source: release.HelperBuild{Version: "1", BuildID: "source", Digest: "source"}, Target: release.HelperBuild{Version: "2", BuildID: "target", Digest: "target"}, PID: desktop.PID, ProcessStart: desktop.ProcessStart, Predecessor: &receipt, LeaseIdentity: &lease, StagedIdentity: release.HelperIdentity{Device: "5", Inode: "6"}, StagedBirth: "birth"}
	c := updaterdomain.RequestClosedUpdate()
	if c.Route(updaterdomain.EngineAbsent) != updaterdomain.ClaimProfile || !c.MaySettleLocally(updaterdomain.ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, Engine: updaterdomain.EngineAbsent, PreviousWriterGone: true, PreviousHelperGone: true}) || !c.RequestQuit(desktop, "old") || !c.AdmitClosure(desktop, updaterdomain.Closure{}, closure) {
		t.Fatal("could not admit closure")
	}
	return &senderFixture{request: req, closure: closure}, c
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
