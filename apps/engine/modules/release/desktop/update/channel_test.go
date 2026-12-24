package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

// gone is a command whose connection ended: it stops waiting at once, with what
// the service then said or with nothing, and never with a refusal. Nothing reads
// either answer.
func gone(t *testing.T, pending <-chan envelope.Outcome) {
	t.Helper()
	if outcome := result(t, pending); outcome.Status != "ok" && outcome.Code != "update_command_pending" {
		t.Fatalf("%+v", outcome)
	}
}

// lostChannel is what every way of losing the desktop leaves behind: nothing
// outstanding, no answer admitted and no other service.
func (f *fixture) lostChannel() wire.ReleaseUpdateState {
	t := f.t
	t.Helper()
	synctest.Wait()
	state := f.state()
	if !state.Lost || state.Pending != 0 {
		t.Fatalf("%+v", state)
	}
	is(t, f.call("release.update.open", deadlined(map[string]any{"ports": ported()})), "unavailable", "update_unavailable")
	if f.poll() != nil {
		t.Fatal("an effect left a lost channel")
	}
	return state
}

func TestALostPipeWithADownloadOut(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		transfer, download := f.downloading()
		f.hangUp()
		gone(t, download)
		state := f.lostChannel()
		// The transfer may have happened: unknown, never refused.
		if state.View.Phase != "failed" || state.View.RecoveryRequired == nil || !*state.View.RecoveryRequired {
			t.Fatalf("%+v", state.View)
		}
		is(t, f.reply(transfer, staged), "refused", "update_effect_not_outstanding")
		is(t, f.call("release.update.progress", map[string]any{"effect": value(transfer.Effect), "stage": "verifying"}), "refused", "update_effect_not_outstanding")
		if err := f.adapter.Shutdown(); err != nil {
			t.Fatal(err)
		}
	})
}

// A taken write may still land, so the close that follows is never clean.
func TestALostPipeWithAWriteOut(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeOnQuit"))
		written := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		f.take(rules.WriteQuitPreference)
		f.hangUp()
		gone(t, written)
		f.lostChannel()
		is(t, f.call("release.update.close", deadlined(nil)), "unknown", "update_close_unconfirmed")
		if err := f.adapter.Shutdown(); !errors.Is(err, errUnconfirmed) {
			t.Fatal("reported clean", err)
		}
	})
}

// A write still queued certainly never left, so it is refused and the close is
// confirmed.
func TestALostPipeWithSomethingQueued(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeOnQuit"))
		written := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		f.hangUp()
		gone(t, written)
		f.lostChannel()
		is(t, f.call("release.update.close", deadlined(nil)), "ok", "")
		if err := f.adapter.Shutdown(); err != nil {
			t.Fatal(err)
		}
	})
}

// An effect whose reply did not reach the desktop is never handed out again, so
// the channel is over.
func TestAnUndeliveredEffectEndsTheChannel(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		check := f.command("check")
		reply := f.methods["release.update.next"].AfterReply
		poll := func() envelope.Request {
			request := f.request("release.update.next", map[string]any{"deadlineMillis": within(time.Millisecond)})
			f.serve("release.update.next", request)
			return request
		}
		request := f.request("release.update.next", map[string]any{"deadlineMillis": within(time.Millisecond)})
		publication := decode[wire.ReleaseUpdateNextResult](t, f.serve("release.update.next", request)).Effect
		reply(request, true)
		if publication == nil || f.state().Lost {
			t.Fatal("a delivered effect ended the channel")
		}
		// The publication is unanswered, so this poll takes nothing: losing its
		// empty reply loses nothing.
		reply(poll(), false)
		if f.state().Lost {
			t.Fatal("an empty reply ended the channel")
		}
		is(t, f.reply(*publication, doneBody), "ok", "")
		synctest.Wait()
		reply(poll(), false)
		is(t, result(t, check), "ok", "")
		f.lostChannel()
		if _, kept := f.adapter.carried[request.RequestID]; kept {
			t.Fatal("an answered request is retained")
		}
	})
}

// The server is real here: open waits for effects the same connection performs,
// and every request behind it is still read. The pipe ending ends the channel.
func TestAWaitingCommandLeavesThePipeReaderFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		server, err := desktopserver.New(desktopserver.Config{BuildID: "build", ProfileID: "test", Generation: "generation", Methods: f.methods})
		if err != nil {
			t.Fatal(err)
		}
		in, requests := io.Pipe()
		responses, out := io.Pipe()
		served := make(chan error, 1)
		go func() { served <- server.Serve(context.Background(), in, out) }()
		received := make(chan wire.Response, 16)
		go func() {
			for {
				data, err := ipc.ReadFrame(responses)
				if err != nil {
					return
				}
				var response wire.Response
				if json.Unmarshal(data, &response) != nil {
					return
				}
				received <- response
			}
		}()
		// A failed assertion still ends the server.
		defer func() {
			_ = requests.Close()
			_ = responses.Close()
		}()
		sequence := 0
		send := func(method string, body any) string {
			t.Helper()
			sequence++
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			call := wire.Call{Body: raw}
			if method != "core.handshake" {
				call.Context = &wire.Context{ProfileId: "test", BackendGeneration: "generation"}
			}
			if wire.RequiresOperationID(method) {
				operation := "operation-" + strconv.Itoa(sequence)
				call.OperationId = &operation
			}
			id := "desktop-call:a0000000-0000-4000-8000-000000000001:" + strconv.Itoa(sequence)
			data, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: call})
			if err != nil || ipc.WriteFrame(requests, data) != nil {
				t.Fatal(method, err)
			}
			return id
		}
		// Replies of handlers beside the reader come in no promised order, so
		// each is kept under its request until asked for.
		arrived := map[string]wire.Response{}
		reply := func(id string) string {
			t.Helper()
			synctest.Wait()
			for len(received) != 0 {
				response := <-received
				if response.Id == nil {
					t.Fatalf("%+v", response.Error)
				}
				arrived[*response.Id] = response
				synctest.Wait()
			}
			response, ok := arrived[id]
			if !ok {
				t.Fatal("no reply: the reader is held")
			}
			if response.Result == nil || response.Result.Status != "ok" {
				t.Fatalf("%+v %+v", response.Result, response.Error)
			}
			return string(response.Result.Data)
		}
		reply(send("core.handshake", map[string]any{"protocolMajor": wire.ProtocolMajor, "protocolMinor": wire.ProtocolMinor, "buildId": "build", "profileId": "test"}))
		opening := send("release.update.open", deadlined(map[string]any{"ports": ported()}))
		var next wire.ReleaseUpdateNextResult
		taken := reply(send("release.update.next", map[string]any{"deadlineMillis": within(time.Second)}))
		if json.Unmarshal([]byte(taken), &next) != nil || next.Effect == nil || next.Effect.Kind != string(rules.RecoverRetained) {
			t.Fatal(taken)
		}
		status := reply(send("release.update.status", map[string]any{}))
		var state wire.ReleaseUpdateState
		if json.Unmarshal([]byte(status), &state) != nil || !state.Initializing || state.Pending != 1 {
			t.Fatal(status)
		}
		// The desktop answers on the same pipe, and a command that then waits for
		// an effect holds it no more than open did.
		answered := func(effect wire.ReleaseUpdateEffect, body map[string]any) {
			t.Helper()
			reply(send("release.update.answer", map[string]any{"effect": value(effect.Effect), "kind": effect.Kind, "body": body}))
		}
		answered(*next.Effect, nothing)
		reply(opening)
		send("release.update.check", deadlined(map[string]any{"manual": true}))
		// The check runs beside the reader: its first publication says it began.
		taken = reply(send("release.update.next", map[string]any{"deadlineMillis": within(time.Second)}))
		var published wire.ReleaseUpdateNextResult
		if json.Unmarshal([]byte(taken), &published) != nil || published.Effect == nil || published.Effect.Kind != string(rules.Publish) {
			t.Fatal(taken)
		}
		status = reply(send("release.update.status", map[string]any{}))
		if json.Unmarshal([]byte(status), &state) != nil || state.View.Phase != "checking" {
			t.Fatal(status)
		}
		// The desktop goes while a command waits for it.
		if err := requests.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		<-served
		is(t, f.call("release.update.status", map[string]any{}), "ok", "")
		if state := f.state(); !state.Lost {
			t.Fatalf("Lose was not called: %+v", state)
		}
		if err := f.adapter.Shutdown(); err != nil {
			t.Fatal(err)
		}
	})
}
