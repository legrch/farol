//go:build darwin || linux

package connector

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// coded requires a failure of this code.
func coded(t *testing.T, err error, want string) {
	t.Helper()
	var classified *failure.Error
	if !errors.As(err, &classified) || classified.Code() != want {
		t.Errorf("want %s, got %v", want, err)
	}
}

func TestAnOperationUnderWayIsNamedBeforeTheLimit(t *testing.T) {
	member, peer := joined(t)
	effect := start(bounded(t), member, write("op"))
	request := peer.request()
	for range unanswered - 1 {
		start(bounded(t), member, list(`{}`))
		peer.request()
	}
	_, err := member.Call(bounded(t), write("op"))
	kind(t, err, failure.Refused, secret)
	coded(t, err, codeDuplicate)
	_, err = member.Call(bounded(t), write("other"))
	coded(t, err, codeBusy)
	// Neither took a place in the stream.
	peer.reply(request, "ok", "", "")
	<-effect
	start(bounded(t), member, list(`{}`))
	if next := peer.request(); sequence(next) != "34" {
		t.Fatal(next.Id)
	}
}

// stalled holds the writer inside a large frame. finish takes the rest of it and
// answers it.
func stalled(t *testing.T, member clientport.Member, p *peer) (finish func()) {
	t.Helper()
	large := start(bounded(t), member, list(`{"v":"`+strings.Repeat("x", 900_000)+`"}`))
	var header [4]byte
	if _, err := io.ReadFull(p.conn, header[:]); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		data := make([]byte, binary.BigEndian.Uint32(header[:]))
		var request wire.Request
		if _, err := io.ReadFull(p.conn, data); err != nil || json.Unmarshal(data, &request) != nil {
			t.Fatal("the large frame", err)
		}
		p.reply(request, "ok", "", "")
		if got := <-large; got.err != nil {
			t.Fatal(got.err)
		}
	}
}

func TestARequestDoesNotWaitLongForAStalledWriter(t *testing.T) {
	member, peer, timers := timed(t)
	finish := stalled(t, member, peer)
	second := start(bounded(t), member, write("op"))
	timers.Fire(armed(t, timers, turnTime, 1), time.Time{})
	err := (<-second).err
	kind(t, err, failure.Unavailable, secret)
	coded(t, err, codeBusy)
	finish()
	start(bounded(t), member, list(`{}`))
	if next := peer.request(); sequence(next) != "3" || next.Method != "computer.workspace.list" {
		t.Fatal("the refused request was sent", next.Id, next.Method)
	}
}

// A request takes its place after the one it has to follow, and only for as long
// as a request waits at all.
func TestARequestFollowsTheOneBeforeIt(t *testing.T) {
	member, peer, timers := timed(t)
	before := make(chan struct{})
	placed := make(chan struct{})
	call := write("op")
	call.After, call.Placed = before, func() { close(placed) }
	second := start(bounded(t), member, call)
	armed(t, timers, turnTime, 1)
	start(bounded(t), member, list(`{}`))
	if first := peer.request(); first.Method != "computer.workspace.list" {
		t.Fatal("the request did not wait", first.Method)
	}
	select {
	case <-placed:
		t.Fatal("placed before its turn")
	default:
	}
	close(before)
	next := peer.request()
	if next.Method != call.Method {
		t.Fatal(next.Method)
	}
	<-placed
	peer.reply(next, "ok", "", "")
	<-second

	call.After, call.Placed = make(chan struct{}), func() { t.Error("placed without its turn") }
	late := start(bounded(t), member, call)
	timers.Fire(armed(t, timers, turnTime, 2), time.Time{})
	err := (<-late).err
	kind(t, err, failure.Unavailable, secret)
	coded(t, err, codeBusy)
}

func TestAWithdrawnRequestIsNotWritten(t *testing.T) {
	member, peer, timers := timed(t)
	finish := stalled(t, member, peer)
	withdraw := make(chan struct{})
	call := write("op")
	call.Withdrawn = withdraw
	second := start(bounded(t), member, call)
	armed(t, timers, turnTime, 1)
	close(withdraw)
	err := (<-second).err
	kind(t, err, failure.Refused, secret)
	coded(t, err, codeCancelled)
	finish()
	// Withdrawn while the writer is free, it is refused too.
	_, err = member.Call(bounded(t), call)
	coded(t, err, codeCancelled)
	start(bounded(t), member, list(`{}`))
	if next := peer.request(); sequence(next) != "3" || next.Method != "computer.workspace.list" {
		t.Fatal("the withdrawn request was sent", next.Id, next.Method)
	}
}

// The engine bounds the body it is given, so the frame carries it as it is.
func TestTheFrameCarriesTheBodyAsGiven(t *testing.T) {
	member, peer := joined(t)
	for _, body := range []string{`{"stdin":"` + strings.Repeat("&", 100_000) + `"}`, `{"stdin":"<>"}`} {
		out := start(bounded(t), member, list(body))
		request := peer.request()
		if string(request.Params.Body) != body {
			t.Fatalf("%d bytes for %d: %.80s", len(request.Params.Body), len(body), request.Params.Body)
		}
		peer.reply(request, "ok", "", "")
		if got := <-out; got.err != nil {
			t.Fatal(got.err)
		}
	}
}
