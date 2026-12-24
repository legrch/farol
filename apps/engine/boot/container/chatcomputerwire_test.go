package container

// CPU aggregate through the real framed Server and Go Chat/Computer owners.
// Native storage, filesystem and physical browser remain explicit doubles.
import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	browserdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/browser"
	desktopserver "github.com/legrch/farol/pkg/server"
)

// chatComputerWireConnectOwned serves the owners composed beside the relay too.
func chatComputerWireConnectOwned(t *testing.T, f *chatComputerFixture, computer *ComputerIngress, r *owners) *taskWireTestPeer {
	t.Helper()
	relay, err := NewChatComputerIngress(f.ingress, computer)
	if err != nil {
		t.Fatal(err)
	}
	r.chatComputer = relay
	return chatComputerWireServe(t, f, *r)
}

func chatComputerWireServe(t *testing.T, f *chatComputerFixture, served owners) *taskWireTestPeer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	browser, err := browserdesktop.New(ctx, f.ingress.Peer())
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	served.browser = browser
	runtime := &nativeRuntime{owners: served}
	methods, err := runtime.Methods()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	server, err := desktopserver.New(desktopserver.Config{BuildID: "chat-computer", ProfileID: "profile", Generation: "backend", Methods: methods})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, input, output) }()
	t.Cleanup(func() {
		cancel()
		send.Close()
		receive.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("CPU chat/computer server did not close")
		}
	})
	p := &taskWireTestPeer{t: t, in: send, out: receive, scope: f.ingress.Peer()}
	r := p.call("core.handshake", "", `{"protocolMajor":2,"protocolMinor":0,"buildId":"chat-computer","profileId":"profile"}`)
	if r.Result == nil || r.Result.Status != "ok" {
		t.Fatal(r)
	}
	return p
}

func chatComputerWireJSON(t *testing.T, v any) string {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
