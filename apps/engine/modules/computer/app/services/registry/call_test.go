package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The transcripts of one call after another, with every byte of every request
// and of every result.
func TestTranscripts(t *testing.T) {
	for _, name := range []string{"validation", "tools-success", "engine-refusal", "engine-unavailable", "read-only", "resent", "task-receipts"} {
		t.Run(name, func(t *testing.T) {
			transcript := object(read(t, golden+"sessions/"+name+".json"))
			cases := map[string]*document.Object{"": transcript}
			if transcript.At("socket") == nil && len(transcript.List("socket")) == 0 {
				cases = map[string]*document.Object{}
				for _, key := range transcript.Keys() {
					value, _ := transcript.Member(key)
					cases[key] = object(value)
				}
			}
			for key, transcript := range cases {
				r := recorded(t, transcript)
				if len(r.calls) == 0 {
					t.Fatal("no call in", key)
				}
				s := r.open(t)
				for i, params := range r.calls {
					s.call(t, params.Text("name"), arguments(params), r.results[i])
				}
				if left := len(s.engine.exchanges); left != 0 {
					t.Errorf("%s: %d recorded requests were not sent", key, left)
				}
			}
		})
	}
}

func TestCallsThatReachNoTool(t *testing.T) {
	s := open(t, nil, nil)
	for name, test := range map[string]struct {
		tool, arguments string
		want            error
	}{
		"unknown":    {"golden_unknown", "{}", capability.ErrUnknownTool},
		"not served": {"computer_shell_start", "{}", capability.ErrUnknownTool},
		"array":      {"computer_workspace_list", "[]", capability.ErrArguments},
		"null":       {"computer_workspace_list", "null", capability.ErrArguments},
		"no JSON":    {"computer_workspace_list", "{", capability.ErrArguments},
		"two values": {"computer_workspace_list", "{}{}", capability.ErrArguments},
	} {
		if out, err := s.Call(context.Background(), test.tool, []byte(test.arguments)); !errors.Is(err, test.want) || out != nil {
			t.Errorf("%s: %s %v", name, out, err)
		}
	}
}
