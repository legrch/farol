//go:build darwin || linux

package session

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestCompletionMustNameTheAdmittedOperation(t *testing.T) {
	c := Completion{
		Admission: session.Admission{
			Binding:     binding,
			SourceEpoch: 2,
			Request:     asked,
		},
		CheckpointID:     "second",
		CheckpointSHA256: strings.Repeat("a", 64),
	}
	value := parsed(t, string(must(EncodeCompletion(c))(t)))
	if got, err := DecodeCompletion(value, binding, asked.OperationID); err != nil || got != c {
		t.Fatal(got, err)
	}
	if _, err := DecodeCompletion(value, binding, "another"); err != completionMismatch {
		t.Fatal(err)
	}
	c.CheckpointSHA256 = "short"
	value = parsed(t, string(must(EncodeCompletion(c))(t)))
	if _, err := DecodeCompletion(value, binding, asked.OperationID); err != Code("CONTEXT_COMPLETION_CORRUPT") {
		t.Fatal(err)
	}
}
