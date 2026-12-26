package host

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/search"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

func TestReadRefusesAReadThatIsNotTheSearchs(t *testing.T) {
	server := serve(t, func(net.Conn) {})
	for _, read := range []selection.Read{
		{URL: page, Limit: 100, Redirected: true},
		{URL: manifest, Limit: 100},
		{URL: "https://api.github.com/user", Limit: 100},
	} {
		if got := server.client().Read(t.Context(), read); got.Refusal != selection.NetworkFailure {
			t.Errorf("%+v = %+v", read, got)
		}
	}
	if asked := server.requests(); len(asked) != 0 {
		t.Errorf("asked %v", asked)
	}
}

func TestSearchReadsThroughTheClient(t *testing.T) {
	server := serve(t, func(connection net.Conn) { write(connection, "HTTP/1.1 200 OK\r\n\r\n[]") })
	result, err := search.New(server.client(), signature.Pin{}).Search(t.Context(), search.SearchQuery{
		Installed: selection.Installed{Version: "0.5.0", BuildVersion: "5"}, Channel: selection.Stable,
	})
	if err != nil || result.Refusal != "" || result.Candidate != nil || len(server.requests()) != 1 {
		t.Fatalf("result = %+v %v after %v", result, err, server.requests())
	}
}

// A search has no time of its own: it relies on each request ending.
func TestAPeerThatNeverAnswersEndsWithTheTime(t *testing.T) {
	for name, greet := range map[string]string{"silent": "", "dripping": "\x16\x03\x03\x40\x00"} {
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				connection, err := listener.Accept()
				if err != nil {
					return
				}
				defer connection.Close()
				// A handshake that is never idle and never complete.
				for part := greet; ; part = greet[:min(len(greet), 1)] {
					if _, err := connection.Write([]byte(part)); err != nil {
						return
					}
					if greet == "" {
						_, _ = connection.Read(make([]byte, 4096))
						_, _ = connection.Read(make([]byte, 1))
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
			}()
			c := trusting(listener.Addr().String(), nil)
			c.documentTime = 300 * time.Millisecond
			started := time.Now()
			got := c.Read(t.Context(), selection.Read{URL: page, Limit: 100})
			if took := time.Since(started); got.Refusal != selection.NetworkFailure || took < c.documentTime || took > 10*time.Second {
				t.Errorf("answer = %+v after %v", got, took)
			}
			_ = listener.Close()
			// The request took its connection with it, unfinished handshake or not.
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				t.Error("the connection outlived its request")
			}
		})
	}
}

func TestACancelledReadIsInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	server := serve(t, func(connection net.Conn) {
		cancel()
		_, _ = connection.Read(make([]byte, 1))
	})
	c := server.client()
	for range 2 {
		if got := c.Read(ctx, selection.Read{URL: page, Limit: 100}); got.Refusal != selection.Interrupted {
			t.Errorf("answer = %+v", got)
		}
	}
	if asked := server.requests(); len(asked) != 1 {
		t.Errorf("asked %v", asked)
	}
}
