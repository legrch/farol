//go:build darwin || linux

package socket

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

// This pure check qualifies only the native fixture's config against the current
// validator. It creates no endpoints and supplies no native startup evidence.
func TestConnectorConfigNativePreflight(t *testing.T) {
	config := testConfig{
		Endpoint: testEndpoint{
			Binding:    nativeBinding(),
			SocketPath: socketParent + "/pending.sock",
			Token:      strings.Repeat("a", 64),
		},
		Methods: map[string]envelope.Method{
			"computer.workspace.list": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) { return nil, nil }},
		},
	}
	if validateListener(config.listener()) != nil {
		t.Fatal("native fixture config failed pure preflight")
	}
	config.Methods["computer.workspace.list"] = envelope.Method{}
	if validateListener(config.listener()) != errTestOwner {
		t.Fatal("missing handler changed preflight refusal classification")
	}
}

// Nil and already canceled contexts stop before entropy or endpoint IO.
func TestConnectorStartupContextDiagnostic(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{{"nil", nil}, {"canceled", canceled}} {
		t.Run(tc.name, func(t *testing.T) {
			listener, stage, err := listen(tc.ctx, ownedBy(nativeBinding()), nil, nil, nil)
			if listener != nil || stage != listenContext || err != errTestOwner {
				t.Fatal("context refusal changed private stage or exact sentinel")
			}
			listener, err = Listen(tc.ctx, ownedBy(nativeBinding()), nil, nil, nil)
			if listener != nil || err != errTestOwner {
				t.Fatal("public context refusal changed exact sentinel")
			}
		})
	}
}

// Synthetic errors only: no listener, network call, or retry is attempted.
func TestConnectorSocketFailureClassificationDoesNotDiscloseHostDetails(t *testing.T) {
	for _, tc := range []struct {
		err   error
		stage listenStage
	}{
		{syscall.EPERM, listenSocketPermission},
		{syscall.EACCES, listenSocketPermission},
		{syscall.ENAMETOOLONG, listenSocketPathTooLong},
		{syscall.EADDRINUSE, listenSocketAddressInUse},
		{errors.New("PRIVATE-PATH-CANARY"), listenSocketListen},
	} {
		err := &net.OpError{
			Op:  "listen",
			Net: "unix",
			Err: &os.PathError{
				Op:   "bind",
				Path: "/PRIVATE-PATH-CANARY",
				Err:  tc.err,
			},
		}
		stage := socketFailure(err)
		if stage != tc.stage {
			t.Fatalf("wrong safe category: %d, want %d", stage, tc.stage)
		}
	}
}
