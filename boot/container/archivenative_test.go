//go:build darwin || linux

package container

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

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	chatarchive "github.com/legrch/farol/modules/chat/app/services/archive"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

// retiredCopyRuntime opens a normal owner whose profile holds one retired,
// unconfirmed stored reply that an earlier, closed writer retained.
func retiredCopyRuntime(t *testing.T) (NativeLaunch, *nativeRuntime, store.RetainRequest) {
	t.Helper()
	launch, current := retirementStorageFixture(t, true)
	oldLaunch, old := retirementStorageFixture(t, true)
	q := store.RetainRequest{Binding: turn.TurnBinding{ProfileID: launch.Profile.ProfileID, BackendGeneration: "generation-1", OwnerID: launch.OwnerID, SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "interrupted-stored-copy", TurnGeneration: 1}, Result: turn.Result{ID: "unconfirmed-result", Outcome: turn.Completed, Code: "COMPLETED"}, Payload: []byte("Synthetic unconfirmed copy <script>literal</script>")}
	if _, err := old.results.Retain(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if err := old.results.Fence(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	// Explicit native fixture relocation, not an actual host crash or an ACK.
	if err := os.Rename(filepath.Join(oldLaunch.Profile.Root, "chat"), filepath.Join(launch.Profile.Root, "chat-retired-11111111-1111-4111-8111-111111111111")); err != nil {
		t.Fatal(err)
	}
	return launch, current, q
}

func TestNativeNormalRetiredArchiveIsIndependentOfActiveWriter(t *testing.T) {
	launch, current, q := retiredCopyRuntime(t)
	methods, err := current.Methods()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"chat.archive.list", "chat.archive.read"} {
		if _, ok := methods[name]; ok {
			t.Fatal("active recovery reader exported by normal owner")
		}
	}
	call := func(name string, value any) *desktop.Outcome {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		method, ok := methods[name]
		if !ok {
			t.Fatal("retired method absent", name)
		}
		out, err := method.Handle(context.Background(), desktop.Request{Body: raw})
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	before := archiveSnapshot(t, launch.Profile.Root)
	out := call("chat.retired.list", wire.ChatArchiveListRequest{After: ""})
	var page wire.ChatArchivePage
	if out.Status != "ok" || json.Unmarshal(out.Data, &page) != nil || page.Observation != "stored_unconfirmed" || !page.Unresolved || len(page.Entries) != 1 {
		t.Fatal("retired copy unavailable beside active writer", out)
	}
	entry := page.Entries[0]
	out = call("chat.retired.read", wire.ChatArchiveReadRequest{Key: entry.Key, Digest: entry.Digest})
	var reply wire.ChatArchiveReply
	if out.Status != "ok" || json.Unmarshal(out.Data, &reply) != nil || reply.Observation != "stored_unconfirmed" || reply.Text != string(q.Payload) {
		t.Fatal("stored copy promoted or lost", out)
	}
	if after := archiveSnapshot(t, launch.Profile.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("retired query changed original state")
	}
	// Revoke the real history authority of this backend: the methods already
	// handed out must refuse before any archive read, without data.
	current.historyAuthority.Close()
	refused := desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}
	if out := call("chat.retired.list", wire.ChatArchiveListRequest{After: ""}); !reflect.DeepEqual(*out, refused) {
		t.Fatal("revoked authority still listed the archive", out)
	}
	if out := call("chat.retired.read", wire.ChatArchiveReadRequest{Key: entry.Key, Digest: entry.Digest}); !reflect.DeepEqual(*out, refused) {
		t.Fatal("revoked authority still read the archive", out)
	}
	if after := archiveSnapshot(t, launch.Profile.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("revoked retired query changed original state")
	}
}

// archiveSnapshot is recoverySnapshot plus every directory and file of the
// profile's retired namespaces, with the same content and physical metadata,
// so a read that touches the retired record it serves is observable.
func archiveSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := recoverySnapshot(t, root)
	retired, err := filepath.Glob(filepath.Join(root, "chat-retired-*"))
	if err != nil || len(retired) == 0 {
		t.Fatal("retired namespace absent", retired, err)
	}
	files := 0
	for _, dir := range retired {
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			var data []byte
			if entry.Type().IsRegular() {
				files++
				if data, err = os.ReadFile(path); err != nil {
					return err
				}
			} else if !entry.IsDir() {
				return fmt.Errorf("unexpected non-regular retired entry: %s", path)
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			// Reads may update access time; content, identity and change times must stay intact.
			var physical unix.Stat_t
			if err := unix.Lstat(path, &physical); err != nil {
				return err
			}
			out[strings.TrimPrefix(path, root)] = fmt.Sprintf("%o:%d:%d:%d:%d:%d:%d:%v:%v:%s", info.Mode(), physical.Dev, physical.Ino, physical.Uid, physical.Gid, physical.Nlink, physical.Size, physical.Mtim, physical.Ctim, data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files == 0 {
		t.Fatal("retired namespace holds no record")
	}
	return out
}

// pausedStore holds a real retired-archive answer after its successful I/O
// and before it returns to the Chat service, so the reader can be closed in
// that window.
type pausedStore struct {
	inner           store.StoredReplyArchive
	reached, resume chan struct{}
}

// hold continues only on the test's own signal; it never releases itself.
func (s *pausedStore) hold() {
	close(s.reached)
	<-s.resume
}
func (s *pausedStore) ListStoredReplies(ctx context.Context, q store.ArchiveListSelection) (*store.ArchivePage, error) {
	page, err := s.inner.ListStoredReplies(ctx, q)
	if err == nil {
		s.hold()
	}
	return page, err
}
func (s *pausedStore) ReadStoredReply(ctx context.Context, q store.ArchiveReadSelection) (*store.ArchivedReply, error) {
	reply, err := s.inner.ReadStoredReply(ctx, q)
	if err == nil {
		s.hold()
	}
	return reply, err
}

// A reader runtime that closes while a retired read is past its successful
// store I/O must not return the observation: the service's final lease
// recheck refuses it. Sequential close after a read does not prove this.
func TestNativeRetiredArchiveClosedDuringStoreIORefusesWithoutData(t *testing.T) {
	for _, method := range []string{"chat.retired.list", "chat.retired.read"} {
		t.Run(method, func(t *testing.T) {
			launch, current, _ := retiredCopyRuntime(t)
			before := archiveSnapshot(t, launch.Profile.Root)
			methods, err := current.Methods()
			if err != nil {
				t.Fatal(err)
			}
			out, err := methods["chat.retired.list"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{"after":""}`)})
			var page wire.ChatArchivePage
			if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &page) != nil || len(page.Entries) != 1 {
				t.Fatal("retired copy unavailable", out, err)
			}
			entry := page.Entries[0]
			// The real authority and the real retired store of this reader,
			// composed as boot/chat.go composes them, with a pause after I/O.
			var scope capability.HistoryReadScope
			lease, err := current.historyAuthority.AdmitHistoryRead(context.Background())
			if err == nil {
				err = lease.WithCurrent(context.Background(), func(s capability.HistoryReadScope) error { scope = s; return nil })
			}
			if err != nil {
				t.Fatal(err)
			}
			store := &pausedStore{inner: result.NewRetiredArchive(result.Root{Path: launch.Profile.Root, ProfileID: scope.ProfileID, Identity: journal.Root{Device: launch.Profile.Device, Inode: launch.Profile.Inode, OwnerUID: uint32(os.Getuid())}}), reached: make(chan struct{}), resume: make(chan struct{})}
			service, err := chatarchive.New(journal.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, chatarchive.Dependencies{Authority: current.historyAuthority, Store: store})
			if err != nil {
				t.Fatal(err)
			}
			// Every exit, a failed assertion included, releases the held store.
			release := sync.OnceFunc(func() { close(store.resume) })
			t.Cleanup(release)
			// Serve through the runtime's own registration, not a fresh adapter map.
			current.retiredArchive = service
			registered, err := current.Methods()
			if err != nil {
				t.Fatal(err)
			}
			body := json.RawMessage(`{"after":""}`)
			if method == "chat.retired.read" {
				body, _ = json.Marshal(wire.ChatArchiveReadRequest{Key: entry.Key, Digest: entry.Digest})
			}
			type result struct {
				out *desktop.Outcome
				err error
			}
			done := make(chan result, 1)
			go func() {
				out, err := registered[method].Handle(context.Background(), desktop.Request{Body: body})
				done <- result{out, err}
			}()
			select {
			case <-store.reached:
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
			var got result
			select {
			case got = <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("retired read hung after its reader closed")
			}
			if got.err != nil || got.out == nil || !reflect.DeepEqual(*got.out, desktop.Outcome{Status: "refused", Code: "CHAT_ARCHIVE_REFUSED"}) {
				t.Fatal("closed reader returned a stored observation", got.out, got.err)
			}
			if after := archiveSnapshot(t, launch.Profile.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("refused retired read changed original state")
			}
		})
	}
}
