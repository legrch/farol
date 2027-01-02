//go:build darwin || linux

package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// native answers a request as a refused command does, with more members of the
// result as they are written.
func native(t *testing.T, request wire.Request, more string) []byte {
	t.Helper()
	whole := string(encoded(t, answerOf(request, "refused", "PROCESS_NATIVE_REFUSED", "")))
	at := len(whole) - 2
	return []byte(whole[:at] + more + `,"data":{"a":"<&>"}` + whole[at:])
}

// The reason is a diagnostic only: one that the wire does not know costs no
// connection and no other effect.
func TestAnUnfamiliarNativeReasonIsUnclassified(t *testing.T) {
	for name, c := range map[string]struct {
		more string
		want string
	}{
		"unfamiliar": {`,"nativeRefusalReason":"a_newer_reason"`, "unclassified"},
		"a number":   {`,"nativeRefusalReason":7`, "unclassified"},
		"missing":    {"", "unclassified"},
		"known":      {`,"nativeRefusalReason":"cwd_fence"`, "cwd_fence"},
	} {
		t.Run(name, func(t *testing.T) {
			member, peer := joined(t)
			first := start(bounded(t), member, write("one"))
			one := peer.request()
			second := start(bounded(t), member, write("two"))
			two := peer.request()
			peer.send(native(t, one, c.more))
			got := <-first
			if got.err != nil || got.answer.Status != "refused" || got.answer.NativeRefusalReason != c.want || string(got.answer.Data) != `{"a":"<&>"}` {
				t.Fatalf("%+v %s %v", got.answer, got.answer.Data, got.err)
			}
			peer.reply(two, "ok", "", "")
			if got := <-second; got.err != nil || got.answer.Status != "ok" {
				t.Fatal(got)
			}
		})
	}
}

func TestNothingElseOfARefusedCommandIsLoosened(t *testing.T) {
	for _, more := range []string{`,"refusalReason":7`, `,"nativeRefusalReason":7,"extra":1`} {
		member, peer := joined(t)
		effect := start(bounded(t), member, write("one"))
		peer.send(native(t, peer.request(), more))
		err := (<-effect).err
		kind(t, err, failure.Unknown, secret)
		coded(t, err, codeResponse)
	}
}
