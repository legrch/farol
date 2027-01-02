//go:build darwin || linux

package chat_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/role"
)

// retiredCopy leaves in the profile of launch one retired, unconfirmed stored
// reply that an earlier, closed writer retained, and answers its text.
func retiredCopy(t *testing.T, launch role.Launch) string {
	t.Helper()
	ctx := context.Background()
	earlier := filepath.Join(role.Directory(t), "chat")
	if err := os.Mkdir(earlier, 0700); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Lstat(earlier, &stat); err != nil {
		t.Fatal(err)
	}
	scope := journal.Scope{
		ProfileID:         launch.Profile.ProfileID,
		BackendGeneration: role.Generation,
	}
	writer, err := resultrepo.NewNative(ctx, ctx, resultrepo.Root{
		Path:      earlier,
		ProfileID: scope.ProfileID,
		Identity: journal.Root{
			Device:   uint64(stat.Dev),
			Inode:    stat.Ino,
			OwnerUID: stat.Uid,
		},
	}, scope, resultrepo.TextLimits(), "create")
	if err != nil {
		t.Fatal(err)
	}
	q := repoport.RetainResultParams{
		Binding: turn.TurnBinding{
			ProfileID:         scope.ProfileID,
			BackendGeneration: scope.BackendGeneration,
			OwnerID:           launch.OwnerID,
			SessionID:         "session",
			TaskID:            "task",
			TaskEpoch:         1,
			ParticipantID:     "participant",
			TurnID:            "turn",
			OperationID:       "interrupted-stored-copy",
			TurnGeneration:    1,
		},
		Result: turn.Result{
			ID:      "unconfirmed-result",
			Outcome: turn.Completed,
			Code:    "COMPLETED",
		},
		Payload: []byte("Synthetic unconfirmed copy <script>literal</script>"),
	}
	if _, err := writer.RetainResult(ctx, q); err != nil {
		t.Fatal(err)
	}
	if err := writer.FenceResults(ctx); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	// Explicit native fixture relocation, not an actual host crash or an ACK.
	if err := os.Rename(earlier, filepath.Join(launch.Profile.Root, "chat-retired-11111111-1111-4111-8111-111111111111")); err != nil {
		t.Fatal(err)
	}
	return string(q.Payload)
}

func TestNativeNormalRetiredArchiveIsIndependentOfActiveWriter(t *testing.T) {
	role.Native(t)
	launch := role.Mutable(t, role.First(t))
	current := role.Start(t, launch, role.Generation)
	text := retiredCopy(t, launch)
	before := profileSnapshot(t, launch.Profile.Root)
	out := current.Call(t, "chat.retired.list", "", wire.ChatArchiveListRequest{After: ""})
	var page wire.ChatArchivePage
	if out.Status != "ok" || json.Unmarshal(out.Data, &page) != nil || page.Observation != "stored_unconfirmed" || !page.Unresolved || len(page.Entries) != 1 {
		t.Fatal("retired copy unavailable beside active writer", out)
	}
	entry := page.Entries[0]
	out = current.Call(t, "chat.retired.read", "", wire.ChatArchiveReadRequest{
		Key:    entry.Key,
		Digest: entry.Digest,
	})
	var reply wire.ChatArchiveReply
	if out.Status != "ok" || json.Unmarshal(out.Data, &reply) != nil || reply.Observation != "stored_unconfirmed" || reply.Text != text {
		t.Fatal("stored copy promoted or lost", out)
	}
	if after := profileSnapshot(t, launch.Profile.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("retired query changed original state")
	}
	// The close ends the history authority of this backend: the methods already
	// handed out must refuse before any archive read, without data.
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	before = profileSnapshot(t, launch.Profile.Root)
	refused := envelope.Outcome{
		Status: "refused",
		Code:   "CHAT_ARCHIVE_REFUSED",
	}
	if out := current.Call(t, "chat.retired.list", "", wire.ChatArchiveListRequest{After: ""}); !reflect.DeepEqual(*out, refused) {
		t.Fatal("revoked authority still listed the archive", out)
	}
	if out := current.Call(t, "chat.retired.read", "", wire.ChatArchiveReadRequest{
		Key:    entry.Key,
		Digest: entry.Digest,
	}); !reflect.DeepEqual(*out, refused) {
		t.Fatal("revoked authority still read the archive", out)
	}
	if after := profileSnapshot(t, launch.Profile.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("revoked retired query changed original state")
	}
}

// A reader runtime that closes while a retired read is past its successful
// store I/O must not return the observation: the service's final lease
// recheck refuses it. Sequential close after a read does not prove this.
func TestNativeRetiredArchiveClosedDuringStoreIORefusesWithoutData(t *testing.T) {
	for _, method := range []string{"chat.retired.list", "chat.retired.read"} {
		t.Run(method, func(t *testing.T) {
			role.Native(t)
			launch := role.Mutable(t, role.First(t))
			current := role.Start(t, launch, role.Generation)
			retiredCopy(t, launch)
			before := profileSnapshot(t, launch.Profile.Root)
			page := role.Data[wire.ChatArchivePage](t, current.Call(t, "chat.retired.list", "", wire.ChatArchiveListRequest{After: ""}))
			if len(page.Entries) != 1 {
				t.Fatal("retired copy unavailable", page)
			}
			var body any = wire.ChatArchiveListRequest{After: ""}
			if method == "chat.retired.read" {
				body = wire.ChatArchiveReadRequest{
					Key:    page.Entries[0].Key,
					Digest: page.Entries[0].Digest,
				}
			}
			reached, resume := make(chan struct{}), make(chan struct{})
			// Every exit, a failed assertion included, releases the held read.
			release := sync.OnceFunc(func() { close(resume) })
			t.Cleanup(release)
			probe := role.NewProbe(t, launch.Profile.Root)
			probe.On, probe.Act = "archive recheck", func() { close(reached); <-resume }
			type answer struct {
				out *envelope.Outcome
				err error
			}
			done := make(chan answer, 1)
			go func() {
				out, err := current.Ask(probe, method, "", body)
				done <- answer{out, err}
			}()
			select {
			case <-reached:
			case <-time.After(30 * time.Second):
				t.Fatal("store I/O never completed")
			}
			closed := make(chan error, 1)
			go func() { closed <- current.Close() }()
			select {
			case err := <-closed:
				if err != nil {
					t.Fatal("reader close failed", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("reader close waited for an in-flight retired read")
			}
			release()
			var got answer
			select {
			case got = <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("retired read hung after its reader closed")
			}
			if got.err != nil || got.out == nil || !reflect.DeepEqual(*got.out, envelope.Outcome{
				Status: "refused",
				Code:   "CHAT_ARCHIVE_REFUSED",
			}) {
				t.Fatal("closed reader returned a stored observation", got.out, got.err)
			}
			if after := profileSnapshot(t, launch.Profile.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("refused retired read changed original state")
			}
		})
	}
}

// profileSnapshot is every directory and file below root with its content and
// physical metadata, the access time aside: a read may update that one.
func profileSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out, retired := map[string]string{}, 0
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var data []byte
		if entry.Type().IsRegular() {
			if data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		var physical unix.Stat_t
		if err := unix.Lstat(path, &physical); err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if strings.HasPrefix(name, "chat-retired-") && entry.Type().IsRegular() {
			retired++
		}
		out[name] = fmt.Sprintf("%o:%d:%d:%d:%d:%d:%d:%v:%v:%s", physical.Mode, physical.Dev, physical.Ino, physical.Uid, physical.Gid, physical.Nlink, physical.Size, physical.Mtim, physical.Ctim, data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if retired == 0 {
		t.Fatal("retired namespace holds no record")
	}
	return out
}
