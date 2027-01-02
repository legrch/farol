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

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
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
	root := resultrepo.Root{
		Path:      chat,
		ProfileID: profileID,
		Identity: journal.Root{
			Device:   uint64(physical.Dev),
			Inode:    uint64(physical.Ino),
			OwnerUID: physical.Uid,
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	owner, err := resultrepo.NewNative(ctx, ctx, root, journal.Scope{
		ProfileID:         profileID,
		BackendGeneration: generation,
	}, resultrepo.TextLimits(), "open")
	must(err)
	// Never remove/repair a prior unknown fence or retry a failed publication.
	records := make([]stored, 0, 33)
	for i := 1; i <= 33; i++ {
		text := fmt.Sprintf("Synthetic stored reply %02d\n<script>plain text only</script>\nOutcome remains unconfirmed. ✓", i)
		q := repoport.RetainResultParams{
			Binding: turn.TurnBinding{
				ProfileID:         profileID,
				BackendGeneration: generation,
				OwnerID:           "owner-desktop",
				SessionID:         "fixture-session",
				TaskID:            "fixture-task",
				TaskEpoch:         1,
				ParticipantID:     "fixture-participant",
				TurnID:            fmt.Sprintf("fixture-turn-%d", i),
				OperationID:       fmt.Sprintf("fixture-result-operation-%d", i),
				TurnGeneration:    1,
			},
			Result: turn.Result{
				ID:      fmt.Sprintf("fixture-result-%d", i),
				Outcome: turn.Completed,
				Code:    "COMPLETED",
			},
			Payload: []byte(text),
		}
		receipt, err := owner.RetainResult(ctx, q)
		must(err)
		records = append(records, stored{
			Operation: q.Binding.OperationID,
			Digest:    hex.EncodeToString(receipt.Publication.Digest[:]),
			Text:      text,
		})
	}
	must(owner.FenceResults(ctx))
	must(owner.Close())
	// The unknown fence stands beside the copies, and each commit names its
	// record's publication digest under the record's key.
	_, err = os.Lstat(filepath.Join(chat, "chat-results", "chat-results.unknown"))
	must(err)
	commits, err := filepath.Glob(filepath.Join(chat, "chat-results", "*.commit"))
	must(err)
	if len(commits) != len(records) {
		panic("stored commits differ from the retained records")
	}
	keys := make(map[string]string, len(commits))
	for _, name := range commits {
		digest, err := os.ReadFile(name)
		must(err)
		keys[string(digest)] = strings.TrimSuffix(filepath.Base(name), ".commit")
	}
	archive := resultrepo.NewArchive(root, resultrepo.ArchiveOptions{})
	for i := range records {
		var digest [32]byte
		_, err := hex.Decode(digest[:], []byte(records[i].Digest))
		must(err)
		records[i].Key = keys[records[i].Digest]
		reply, err := archive.ReadStoredReply(ctx, repoport.ArchiveReadSelection{
			ProfileID: profileID,
			OwnerID:   "owner-desktop",
			Key:       records[i].Key,
			Digest:    digest,
		})
		must(err)
		if reply.Summary.OperationID != records[i].Operation || reply.Text != records[i].Text {
			panic("stored observation differs from the original Retain receipt")
		}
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
