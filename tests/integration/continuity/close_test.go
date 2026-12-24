//go:build darwin || linux

package continuity_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	store "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	"github.com/legrch/farol/transport/desktop"
)

// A close ends a restore that waits for the fence's mutation directory, which a
// raiser that died left: nothing is written yet.
func TestACloseEndsTheWaitForAFenceThatWasLeftHeld(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	kept, err := store.New(filepath.Join(directory, "context-continuity"), store.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	binding := session.Binding{OwnerID: "owner", TaskID: "task", HostThreadID: "thread", SessionID: "session", ProviderProfileID: "profile", ModelID: "model", Mode: "mode"}
	// A summary that may have left, so that the restore raises its fence.
	if err := kept.Save(ctx, session.New(binding), nil); err != nil {
		t.Fatal(err)
	}
	if err := kept.PutAttempt(ctx, session.Attempt{OperationID: "operation", Binding: binding,
		Source: session.CanonicalHistory, SourceBoundary: "boundary", Phase: session.PossibleSend}); err != nil {
		t.Fatal(err)
	}
	authority := filepath.Join(directory, "secure-mcp-connector", "computer-authority")
	left := filepath.Join(authority, "execution-fence-mutation.lock")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	contexts, err := container.Contexts(func(build func(string) error) error { return build(directory) }, container.ContextFences)
	if err != nil {
		t.Fatal(err)
	}
	methods := contexts.Methods()
	contextCall(t, methods, "chat.session.open", `{"owner":"owner","profile":"profile"}`)
	contextCall(t, methods, "chat.session.restore", `{"tasks":[],"loaded":false,"model":"model"}`)
	// The restore is waiting for the right to raise by now.
	time.Sleep(200 * time.Millisecond)
	closing, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := contexts.Seal(closing); err != nil {
		t.Fatal("the close waited for a fence that was left held", err)
	}
	if entries, err := os.ReadDir(filepath.Join(authority, "execution-fence")); err == nil && len(entries) != 0 {
		t.Fatal("something was raised", entries)
	}
}

func contextCall(t *testing.T, methods map[string]desktop.Method, method, body string) {
	t.Helper()
	out, err := methods[method].Handle(ctx, desktop.Request{RequestID: "request", OperationID: "operation-desktop", Body: json.RawMessage(body)})
	if err != nil || out.Status != "ok" {
		t.Fatal(method, out, err)
	}
}
