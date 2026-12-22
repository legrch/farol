package turn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
)

// A claimed ticket whose issuance is rendered by encode instead of the SSE
// encoder composition injects.
func callerClaimed(t *testing.T, encode func(*callerFixture, conversation.Frame) ([]byte, error)) (*callerFixture, wire.ChatCallerBegin, wire.ChatCallerHandle) {
	t.Helper()
	f := newCallerFixture(t)
	f.caller = NewCaller(f.ingress, func(frame conversation.Frame) ([]byte, error) { return encode(f, frame) })
	h := f.start(t, "delivery-caller", chatInput(true))
	in := chatCallerInput(h)
	token := callerData[wire.ChatCallerHandle](t, f, "chat.caller.begin", "begin", wireJSON(t, in), "ChatCallerHandle")
	if err := f.caller.claim(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	return f, in, token
}

func TestCallerIssueDeliversTheInjectedEncodingWithoutTheTableLock(t *testing.T) {
	var expected bytes.Buffer
	var sequences []uint64
	f, _, token := callerClaimed(t, func(f *callerFixture, frame conversation.Frame) ([]byte, error) {
		if !f.caller.mu.TryLock() {
			t.Fatal("table lock held across encoding")
		}
		f.caller.mu.Unlock()
		sequences = append(sequences, frame.Sequence)
		encoded := fmt.Appendf(nil, "%d:%s;", frame.Sequence, frame.Type)
		expected.Write(encoded)
		return encoded, nil
	})
	out := callerData[wire.ChatCallerDelivery](t, f, "chat.caller.issue", "issue", wireJSON(t, token), "ChatCallerDelivery")
	sum := sha256.Sum256(expected.Bytes())
	if len(sequences) < 2 || out.Data != expected.String() || out.DataSHA256 != hex.EncodeToString(sum[:]) || out.DataBytes != fmt.Sprint(expected.Len()) || out.FirstSequence != fmt.Sprint(sequences[0]) || out.LastSequence != fmt.Sprint(sequences[len(sequences)-1]) || out.Handle != token || out.IssuanceId == "" {
		t.Fatal("issuance differs from the injected encoding", out)
	}
}

// The raw bound, the escaped response bound and an encoder failure each spend
// the one issuance; none of them spends the output.
func TestCallerIssueFailureNeverReopensIssuance(t *testing.T) {
	broken := errors.New("controlled encoder failure")
	// The controlled group has eight frames: the first carries data, each other
	// one byte.
	const others = 7
	for _, c := range []struct {
		name string
		data []byte
		err  error
		want string
	}{
		{"exact raw bound", bytes.Repeat([]byte("a"), 512*1024-others), nil, ""},
		{"over raw bound", bytes.Repeat([]byte("a"), 512*1024-others+1), nil, "chat_caller_issue_bound"},
		{"escaped response", bytes.Repeat([]byte("<"), 200000), nil, "chat_caller_frame_bound"},
		{"encoder", nil, broken, broken.Error()},
		{"empty", nil, nil, "chat_caller_issue_invalid"},
	} {
		t.Run(c.name, func(t *testing.T) {
			first := true
			f, in, token := callerClaimed(t, func(*callerFixture, conversation.Frame) ([]byte, error) {
				if !first {
					return []byte("a"), nil
				}
				first = false
				return c.data, c.err
			})
			out, err := callerWireCall(t, f, "chat.caller.issue", "issue", wireJSON(t, token))
			if c.want == "" {
				if err != nil || out == nil || out.Status != "ok" {
					t.Fatal(err)
				}
			} else {
				if out != nil {
					t.Fatal("refused issuance published", out.Status)
				}
				chatCallerRefused(t, c.name, err, c.want)
			}
			_, err = f.caller.issue(context.Background(), token)
			chatCallerRefused(t, "reissue", err, "chat_caller_issue_unavailable")
			if out, err := f.caller.output(context.Background(), chatCallerAccept(token, in)); err != nil || out == nil {
				t.Fatal("issue spent the output", err)
			}
		})
	}
}

// The owner returns a concrete group, so the checks on what it answered are
// driven with published values directly.
func TestCallerGroupAcceptsOnlyTheWholeOriginalGroup(t *testing.T) {
	correlation := conversation.ComputerContext{UserTurnID: "user", ReplyID: "reply", SourceSequence: 3}
	token := wire.ChatCallerHandle{ProducerOperationId: "producer", CallId: "call"}
	issued := func(first uint64, frames int) *conversation.CallerDelivery {
		out := &conversation.CallerDelivery{Context: correlation, ProducerOperationID: "producer", Call: conversation.CallerFunctionCall{CallID: "call"}, FirstSequence: first, LastSequence: first + uint64(frames) - 1}
		for n := range frames {
			out.Frames = append(out.Frames, conversation.Frame{Sequence: first + uint64(n)})
		}
		return out
	}
	s := NewCaller(nil, func(frame conversation.Frame) ([]byte, error) { return frame.JSON, nil })
	sized := func(sizes ...int) *conversation.CallerDelivery {
		out := issued(7, len(sizes))
		for n, size := range sizes {
			out.Frames[n].JSON = bytes.Repeat([]byte("a"), size)
		}
		return out
	}
	for name, size := range map[string]int{"one frame": 1, "128 frames": 128} {
		group := issued(7, size)
		for n := range group.Frames {
			group.Frames[n].JSON = []byte{byte('a' + n%26)}
		}
		if data, err := s.group(correlation, token, group); err != nil || len(data) != size || data[0] != 'a' {
			t.Fatal(name, err)
		}
	}
	if data, err := s.group(correlation, token, sized(512*1024-1, 1)); err != nil || len(data) != 512*1024 {
		t.Fatal("exact bound over two frames", err)
	}
	_, err := s.group(correlation, token, sized(512*1024, 1))
	chatCallerRefused(t, "bound", err, "chat_caller_issue_bound")
	_, err = s.group(correlation, token, nil)
	chatCallerRefused(t, "nil", err, "chat_caller_issue_crossed")
	for name, cross := range map[string]func(*conversation.CallerDelivery){
		"context":  func(d *conversation.CallerDelivery) { d.Context.SourceSequence++ },
		"producer": func(d *conversation.CallerDelivery) { d.ProducerOperationID = "other" },
		"call":     func(d *conversation.CallerDelivery) { d.Call.CallID = "other" },
		"zero first": func(d *conversation.CallerDelivery) {
			*d = *issued(0, 2)
		},
		"reversed":      func(d *conversation.CallerDelivery) { d.LastSequence = d.FirstSequence - 1 },
		"129 frames":    func(d *conversation.CallerDelivery) { *d = *issued(7, 129) },
		"missing frame": func(d *conversation.CallerDelivery) { d.Frames = d.Frames[:1] },
		"extra frame":   func(d *conversation.CallerDelivery) { d.LastSequence-- },
	} {
		group := issued(7, 2)
		cross(group)
		_, err = s.group(correlation, token, group)
		chatCallerRefused(t, name, err, "chat_caller_issue_crossed")
	}
	for name, at := range map[string]int{"first": 0, "last": 1} {
		group := issued(7, 2)
		group.Frames[0].JSON, group.Frames[1].JSON = []byte("a"), []byte("b")
		group.Frames[at].Sequence++
		_, err = s.group(correlation, token, group)
		chatCallerRefused(t, name, err, "chat_caller_issue_gap")
	}
}

// A hole inside the group keeps the receiver's range, count and digest valid, so
// the issuer refuses it. The issuance stays spent and the output available.
func TestCallerIssueRefusesAFrameThatCannotBeDelivered(t *testing.T) {
	for name, hole := range map[string][]byte{"missing": nil, "empty": {}, "not text": {255}} {
		frames := 0
		f, in, token := callerClaimed(t, func(*callerFixture, conversation.Frame) ([]byte, error) {
			if frames++; frames == 2 {
				return hole, nil
			}
			return []byte("a"), nil
		})
		out, err := callerWireCall(t, f, "chat.caller.issue", "issue", wireJSON(t, token))
		if out != nil || frames != 2 {
			t.Fatal(name, "published a hole", out, frames)
		}
		chatCallerRefused(t, name, err, "chat_caller_issue_invalid")
		_, err = f.caller.issue(context.Background(), token)
		chatCallerRefused(t, "reissue", err, "chat_caller_issue_unavailable")
		if out, err := f.caller.output(context.Background(), chatCallerAccept(token, in)); err != nil || out == nil {
			t.Fatal("issue spent the output", err)
		}
	}
}
