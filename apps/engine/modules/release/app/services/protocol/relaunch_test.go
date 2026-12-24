package protocol

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"strings"
	"testing"
)

type relaunchCodecFunc func(client.HelperRelaunchHint) ([]byte, error)

func (f relaunchCodecFunc) Relaunch(h client.HelperRelaunchHint) ([]byte, error) { return f(h) }

func TestSidecarRelaunchAddsOnlyClosedExistingPresentationArguments(t *testing.T) {
	r := requestFixture()
	r.Predecessor, r.LeaseIdentity = nil, nil
	mode := "sidecar-only"
	r.RelaunchPresentation = &mode
	s := bindFixture(t, r, codecFixture{})
	mode = "primary"
	args, err := relaunch(s, context.Background(), "completed", release.HelperSelfIdentity{PID: 5678, ProcessStart: "original helper"}, relaunchCodecFunc(func(client.HelperRelaunchHint) ([]byte, error) { return []byte(`{}`), nil }))
	if err != nil || len(args) != 7 || args[2] != "/Applications/Farol.app" || args[4] != "--farol-installed-update-relaunch={}" || args[5] != "--preview-window-mode=secondary-visible" || args[6] != "--sidecar-display-only" {
		t.Fatalf("presentation binding changed: %v %v", args, err)
	}
	got, err := boundRequest(s, context.Background())
	if err != nil || got.RelaunchPresentation == nil || *got.RelaunchPresentation != "sidecar-only" {
		t.Fatal("request did not retain its own presentation copy")
	}
}

func TestRelaunchBindsTargetAndOwnHelperWithoutDispatch(t *testing.T) {
	r := requestFixture()
	s := bindFixture(t, r, codecFixture{})
	helper := release.HelperSelfIdentity{PID: 5678, ProcessStart: "original helper"}
	encoded := []byte(`{"synthetic":"hint"}`)
	var seen client.HelperRelaunchHint
	codec := relaunchCodecFunc(func(h client.HelperRelaunchHint) ([]byte, error) {
		seen = h
		return encoded, nil
	})
	arguments, err := relaunch(s, context.Background(), "completed", helper, codec)
	if err != nil || len(arguments) != 5 || arguments[0] != "/usr/bin/open" || arguments[1] != "-a" || arguments[2] != "/Applications/Farol.app" || arguments[3] != "--args" || arguments[4] != "--farol-installed-update-relaunch="+string(encoded) {
		t.Fatalf("wrong original launch arguments: %v %v", arguments, err)
	}
	if seen.OperationID != r.OperationID || seen.Action != r.Action || seen.Phase != "completed" || seen.BuildID != r.Target.BuildID || seen.Helper != helper || seen.Helper.PID == r.PID {
		t.Fatalf("lost target/self identity: %+v", seen)
	}
	encoded[0] = 'X'
	if strings.Contains(arguments[4], "X") {
		t.Fatal("argument aliases codec bytes")
	}
	// A repeatable value builder grants no one-shot native launch admission.
	if _, err := relaunch(s, context.Background(), "completed", helper, codec); err != nil {
		t.Fatal(err)
	}
}

func TestRelaunchRefusalsAndCancellation(t *testing.T) {
	r := requestFixture()
	s := bindFixture(t, r, codecFixture{})
	helper := release.HelperSelfIdentity{PID: 5678, ProcessStart: "helper"}
	codec := relaunchCodecFunc(func(client.HelperRelaunchHint) ([]byte, error) { return []byte(`{}`), nil })
	for _, completion := range []string{"", "verified", "launch_requested", "rolled_back", "cancel_completed", "rollback_completed"} {
		_, err := relaunch(s, context.Background(), completion, helper, codec)
		requireFailure(t, err, "launch_phase", false)
	}
	for _, identity := range []release.HelperSelfIdentity{{}, {PID: 1, ProcessStart: "helper"}, {PID: 2147483648, ProcessStart: "helper"}, {PID: 2}, {PID: 2, ProcessStart: string([]byte{0xff})}} {
		_, err := relaunch(s, context.Background(), "completed", identity, codec)
		requireFailure(t, err, "launch_helper_identity", false)
	}
	for _, failureCase := range []struct {
		raw      []byte
		err      error
		code     string
		internal bool
	}{
		{nil, nil, "launch_hint_bound", false},
		{[]byte(strings.Repeat("x", 2049)), nil, "launch_hint_bound", false},
		{nil, client.ErrHelperSize, "launch_hint_bound", false},
		{nil, client.ErrHelperEncoding, "internal", true},
		{nil, errors.New("private adapter details"), "internal", true},
	} {
		_, err := relaunch(s, context.Background(), "completed", helper, relaunchCodecFunc(func(client.HelperRelaunchHint) ([]byte, error) { return failureCase.raw, failureCase.err }))
		requireFailure(t, err, failureCase.code, failureCase.internal)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := relaunch(s, ctx, "completed", helper, codec)
	requireFailure(t, err, "canceled", false)
	ctx, cancel = context.WithCancel(context.Background())
	_, err = relaunch(s, ctx, "completed", helper, relaunchCodecFunc(func(client.HelperRelaunchHint) ([]byte, error) { cancel(); return []byte(`{}`), nil }))
	requireFailure(t, err, "canceled", false)
	_, err = relaunch(s, context.Background(), "completed", helper, nil)
	requireFailure(t, err, "internal", true)
	_, err = relaunch(s, nil, "completed", helper, codec)
	requireFailure(t, err, "internal", true)
}

func TestRelaunchLegacyHasNoPrivatePathAndKeepsOriginalHome(t *testing.T) {
	r := requestFixture()
	r.InstallLocation = nil
	s := bindFixture(t, r, codecFixture{})
	helper := release.HelperSelfIdentity{PID: 5678, ProcessStart: "helper"}
	codec := relaunchCodecFunc(func(client.HelperRelaunchHint) ([]byte, error) { return []byte(`{}`), nil })
	arguments, err := relaunch(s, context.Background(), "completed", helper, codec)
	if err != nil || arguments[2] != r.Home+"/Applications/Farol.app" {
		t.Fatalf("legacy route changed: %v %v", arguments, err)
	}
}

func TestRelaunchClassifiesTheCodecFailure(t *testing.T) {
	s := bindFixture(t, requestFixture(), codecFixture{})
	helper := release.HelperSelfIdentity{PID: 5678, ProcessStart: "helper"}
	for _, row := range codecRows(map[string]string{"helper_protocol_size": "launch_hint_bound"}) {
		for _, canceled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(context.Background())
			_, err := relaunch(s, ctx, "completed", helper, relaunchCodecFunc(func(client.HelperRelaunchHint) ([]byte, error) {
				if canceled {
					cancel()
				}
				return []byte(`{}`), row.err
			}))
			cancel()
			requireRow(t, row, canceled, err)
		}
	}
}
