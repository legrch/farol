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
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/role"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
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
	scope := journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: role.Generation}
	writer, err := result.NewNative(ctx, ctx, result.Root{Path: earlier, ProfileID: scope.ProfileID,
		Identity: journal.Root{Device: uint64(stat.Dev), Inode: stat.Ino, OwnerUID: stat.Uid}}, scope, result.TextLimits(), "create")
	if err != nil {
		t.Fatal(err)
	}
	q := store.RetainRequest{Binding: turn.TurnBinding{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration, OwnerID: launch.OwnerID, SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "interrupted-stored-copy", TurnGeneration: 1}, Result: turn.Result{ID: "unconfirmed-result", Outcome: turn.Completed, Code: "COMPLETED"}, Payload: []byte("Synthetic unconfirmed copy <script>literal</script>")}
	if _, err := writer.Retain(ctx, q); err != nil {
		t.Fatal(err)
	}
	if err := writer.Fence(ctx); err != nil {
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
	for _, name := range []string{"chat.archive.list", "chat.archive.read"} {
		if _, ok := current.Methods()[name]; ok {
			t.Fatal("active recovery reader exported by normal owner")
		}
	}
	before := profileSnapshot(t, launch.Profile.Root)
	out := current.Call(t, "chat.retired.list", "", wire.ChatArchiveListRequest{After: ""})
	var page wire.ChatArchivePage
	if out.Status != "ok" || json.Unmarshal(out.Data, &page) != nil || page.Observation != "stored_unconfirmed" || !page.Unresolved || len(page.Entries) != 1 {
		t.Fatal("retired copy unavailable beside active writer", out)
	}
	entry := page.Entries[0]
	out = current.Call(t, "chat.retired.read", "", wire.ChatArchiveReadRequest{Key: entry.Key, Digest: entry.Digest})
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
	refused := desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}
	if out := current.Call(t, "chat.retired.list", "", wire.ChatArchiveListRequest{After: ""}); !reflect.DeepEqual(*out, refused) {
		t.Fatal("revoked authority still listed the archive", out)
	}
	if out := current.Call(t, "chat.retired.read", "", wire.ChatArchiveReadRequest{Key: entry.Key, Digest: entry.Digest}); !reflect.DeepEqual(*out, refused) {
		t.Fatal("revoked authority still read the archive", out)
	}
	if after := profileSnapshot(t, launch.Profile.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("revoked retired query changed original state")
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
