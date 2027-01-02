package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestPutRecoveryWritesTheDesktopsBytes(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	file := filepath.Join(directory, "summary-fence-recovery.json")
	at := time.Date(2026, 12, 23, 14, 5, 6, 7_900_000, time.FixedZone("", 2*3600))
	two, held := 2, false
	for _, c := range []struct {
		recovery repoport.Recovery
		want     string
	}{
		{repoport.Recovery{
			At:         at,
			Status:     "reconciled",
			Unresolved: &two,
		},
			`{"schema":1,"at":"2026-12-23T12:05:06.007Z","status":"reconciled","unresolved":2}` + "\n"},
		{repoport.Recovery{
			At:     at,
			Status: "kept",
			Code:   "CONTEXT_STORE_UNREADABLE",
		},
			`{"schema":1,"at":"2026-12-23T12:05:06.007Z","status":"kept","code":"CONTEXT_STORE_UNREADABLE"}` + "\n"},
		{repoport.Recovery{
			At:     at,
			Status: "kept",
			Code:   "EXECUTION_FENCE_UNRECONCILED",
			Held:   &held,
		},
			`{"schema":1,"at":"2026-12-23T12:05:06.007Z","status":"kept","code":"EXECUTION_FENCE_UNRECONCILED","held":false}` + "\n"},
	} {
		if err := NewRecovery(directory).PutRecovery(context.Background(), c.recovery); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != c.want {
			t.Fatalf("%s %v", got, err)
		}
	}
	for path, mode := range map[string]os.FileMode{
		directory: 0o700,
		file:      0o600,
	} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatal(path, info.Mode(), err)
		}
	}
	// A state directory that cannot be made keeps nothing and says so.
	if err := NewRecovery(filepath.Join(file, "sub")).PutRecovery(context.Background(), repoport.Recovery{At: at}); err == nil {
		t.Fatal("written below a file")
	}
}
