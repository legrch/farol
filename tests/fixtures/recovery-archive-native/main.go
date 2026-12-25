// Command recovery-archive-native prepares synthetic stored copies only inside
// an explicitly owned disposable E2E profile after its original Go child exits.
// It uses real result retention and Fence, but creates no real Browser Send,
// terminal lifecycle, ACK, HistoryOrigin or interrupted workspace operation.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"golang.org/x/sys/unix"
)

type stored struct {
	Operation string `json:"operationId"`
	Key       string `json:"key"`
	Digest    string `json:"digest"`
	Text      string `json:"text"`
}

func main() {
	if len(os.Args) != 6 {
		panic("explicit owned profile, proof, profile ID, original generation and derived user data required")
	}
	profile, proof, profileID, generation := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	base, err := filepath.EvalSymlinks(os.TempDir())
	must(err)
	canonical, err := filepath.EvalSymlinks(profile)
	must(err)
	if canonical != profile || filepath.Dir(profile) != base || !strings.HasPrefix(filepath.Base(profile), "farol-dev-onboarding-startup-") {
		panic("not the owned disposable E2E profile")
	}
	marker := filepath.Join(profile, ".farol-e2e-root")
	var physical unix.Stat_t
	must(unix.Lstat(marker, &physical))
	if physical.Mode&unix.S_IFMT != unix.S_IFREG || physical.Mode&07777 != 0600 || physical.Uid != uint32(os.Geteuid()) || physical.Nlink != 1 {
		panic("invalid owned marker")
	}
	bytes, err := os.ReadFile(marker)
	must(err)
	if string(bytes) != proof || len(proof) != 36 {
		panic("owned marker mismatch")
	}
	// The JS harness supplies desktopIdentity's selected leaf. Validate the
	// physical disposable boundary here without duplicating that identity.
	userData := os.Args[5]
	selected, err := filepath.EvalSymlinks(userData)
	must(err)
	if selected != userData || filepath.Dir(userData) != filepath.Join(profile, "app-data") {
		panic("user data escaped the owned disposable app-data")
	}
	must(unix.Lstat(userData, &physical))
	if physical.Mode&unix.S_IFMT != unix.S_IFDIR || physical.Mode&07777 != 0700 || physical.Uid != uint32(os.Geteuid()) {
		panic("invalid owned user data")
	}
	chat := filepath.Join(userData, "farol-state", "go-core", "chat")
	must(unix.Lstat(chat, &physical))
	root := result.Root{Path: chat, ProfileID: profileID, Identity: journal.Root{Device: uint64(physical.Dev), Inode: uint64(physical.Ino), OwnerUID: physical.Uid}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	owner, err := result.NewNative(ctx, ctx, root, journal.Scope{ProfileID: profileID, BackendGeneration: generation}, result.TextLimits(), "open")
	must(err)
	// Never remove/repair a prior unknown fence or retry a failed publication.
	records := make([]stored, 0, 33)
	for i := 1; i <= 33; i++ {
		text := fmt.Sprintf("Synthetic stored reply %02d\n<script>plain text only</script>\nOutcome remains unconfirmed. ✓", i)
		q := store.RetainRequest{Binding: turn.TurnBinding{ProfileID: profileID, BackendGeneration: generation, OwnerID: "owner-desktop", SessionID: "fixture-session", TaskID: "fixture-task", TaskEpoch: 1, ParticipantID: "fixture-participant", TurnID: fmt.Sprintf("fixture-turn-%d", i), OperationID: fmt.Sprintf("fixture-result-operation-%d", i), TurnGeneration: 1}, Result: turn.Result{ID: fmt.Sprintf("fixture-result-%d", i), Outcome: turn.Completed, Code: "COMPLETED"}, Payload: []byte(text)}
		receipt, err := owner.Retain(ctx, q)
		must(err)
		records = append(records, stored{Operation: q.Binding.OperationID, Digest: hex.EncodeToString(receipt.Publication.Digest[:]), Text: text})
	}
	must(owner.Fence(ctx))
	must(owner.Close())
	archive := result.NewArchive(root, result.ArchiveOptions{})
	seen := 0
	for after := ""; ; {
		page, err := archive.ListStoredReplies(ctx, store.ArchiveListSelection{ProfileID: profileID, OwnerID: "owner-desktop", After: after})
		must(err)
		if !page.Unresolved {
			panic("original UNKNOWN was not observed")
		}
		for _, entry := range page.Entries {
			found := false
			for i := range records {
				if records[i].Operation == entry.OperationID && records[i].Digest == hex.EncodeToString(entry.Digest[:]) && records[i].Key == "" {
					records[i].Key = entry.Key
					seen++
					found = true
					break
				}
			}
			if !found {
				panic("stored observation differs from the original Retain receipt")
			}
		}
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	if seen != len(records) {
		panic("missing stored fixture record")
	}
	must(json.NewEncoder(os.Stdout).Encode(struct {
		Kind    string   `json:"kind"`
		Entries []stored `json:"entries"`
	}{"synthetic-native-retain-then-UNKNOWN-without-terminal-or-ACK", records}))
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
