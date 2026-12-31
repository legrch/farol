//go:build darwin || linux

package codex

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestThreadRefusesAnother(t *testing.T) {
	for name, thread := range map[string]any{"another": map[string]any{"id": "x", "projectId": "one", "cwd": "/a"}, "no project": map[string]any{"id": "t", "projectId": nil, "cwd": "/a"},
		"no folder": map[string]any{"id": "t", "projectId": "one"}, "nothing": nil} {
		r := run(t, "")
		r.said["thread/read"] = func(map[string]any) any { return result(map[string]any{"thread": thread}) }
		if _, err := r.attach().Thread(context.Background(), "t"); refusal(err).Code != codex.ObservationRefused {
			t.Error(name, err)
		}
	}
}
