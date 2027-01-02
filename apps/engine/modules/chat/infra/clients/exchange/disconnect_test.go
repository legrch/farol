package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The end of the desktop's pipe ends a wait at once, for a command the desktop
// took and for one it never did, and nothing is queued after it. Each deadline
// here is ten seconds away.
func TestBrowserExchangeEndsItsWaitsWithThePipe(t *testing.T) {
	for name, delivered := range map[string]bool{
		"delivered": true,
		"queued":    false,
	} {
		t.Run(name, func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			done := beginBrowserCall(b, context.Background(), command)
			var call *clientport.Handout
			if delivered {
				call = nextBrowserCall(t, b)
			} else {
				for b.State().Live == 0 {
					runtime.Gosched()
				}
			}
			b.Disconnect()
			if result := awaitBrowserCall(t, done); !errors.Is(result.err, clientport.ErrPageGone) || result.reply != nil {
				t.Fatal(result.reply, result.err)
			}
			if call != nil && complete(b, wire.BrowserReply{
				CommandId: call.ID,
				Kind:      "send",
				Body:      json.RawMessage(`{}`),
			}) == nil {
				t.Fatal("late reply admitted")
			}
			if reply, err := b.Exchange(context.Background(), command); !errors.Is(err, clientport.ErrPageGone) || reply != nil || b.State().Live != 0 {
				t.Fatal("queued after the pipe ended:", reply, err)
			}
		})
	}
}

// A command whose name was still being made when the pipe ended is not queued.
func TestNoCommandIsQueuedAfterThePipeEnded(t *testing.T) {
	asked, named := make(chan struct{}), make(chan struct{})
	config := configured()
	config.NewID = func() (string, error) { close(asked); <-named; return envelope.NewID() }
	_, _, command := exchangeFixture(t)
	b, err := New(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	done := beginBrowserCall(b, context.Background(), command)
	<-asked
	b.Disconnect()
	close(named)
	if result := awaitBrowserCall(t, done); !errors.Is(result.err, clientport.ErrPageGone) || !errors.Is(result.err, clientport.ErrNotHandedOut) {
		t.Fatal(result.reply, result.err)
	}
	if issued := b.State().Issued; issued != 0 {
		t.Fatal("queued after the pipe ended:", issued)
	}
}

// What decides is whether a poll was given the command, not how the wait ended.
func TestOnlyAnUndeliveredCommandIsProvenNotHandedOut(t *testing.T) {
	for name, end := range map[string]func(*Client, context.CancelFunc){
		"deadline":  func(*Client, context.CancelFunc) {},
		"pipe":      func(b *Client, _ context.CancelFunc) { b.Disconnect() },
		"cancelled": func(_ *Client, cancel context.CancelFunc) { cancel() },
	} {
		for _, delivered := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				b, _, command := exchangeFixture(t)
				attach(t, b)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				began := time.Now()
				done := beginBrowserCall(b, ctx, command)
				synctest.Wait()
				if delivered {
					nextBrowserCall(t, b)
				}
				end(b, cancel)
				result := <-done
				if result.err == nil || errors.Is(result.err, clientport.ErrNotHandedOut) == delivered {
					t.Error(name, delivered, result.err)
				}
				if name == "pipe" && !errors.Is(result.err, clientport.ErrPageGone) {
					t.Error("the end of the pipe is not told", result.err)
				}
				// A peer that attached once has the command's whole time.
				if took := time.Since(began); name == "deadline" && took <= attachWindow {
					t.Error("the window ended the wait for an attached peer", took)
				}
			})
		}
	}
}
