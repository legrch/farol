//go:build darwin || linux

package delivery

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestAReadyUpdateIsRecordedAsTheDesktopReadsIt(t *testing.T) {
	root, r := updateRoot(t), New()
	if r.Offered(root) {
		t.Fatal("an update is offered")
	}
	manifest := selection.Manifest{Version: "1.0.0", ArchiveSize: 7}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for notes, field := range map[string]string{"": "", "A <b> & more": `"notes":"A <b> & more",`} {
		record, err := r.Offer(root, delivery.Ready{Handle: "/h", ID: id, Manifest: manifest, Notes: notes})
		if err != nil || record != digestOf([]byte(content(t, root, readyFile))) {
			t.Fatal(record, err)
		}
		want := `{"schema":"farol.ready-update/1","handle":"/h","manifest":` + string(raw) + `,` + field + `"operation":null,"downloadId":"` + id + `"}` + "\n"
		if got := content(t, root, readyFile); got != want || !r.Offered(root) {
			t.Errorf("record = %s, want %s", got, want)
		}
	}
	if _, err := r.Offer(root, delivery.Ready{Handle: "/h", ID: "short", Manifest: manifest}); err == nil {
		t.Error("a record that no reader takes was written")
	}
}

func TestAnUpdateMayBeOfferedWhereNothingCanBeRead(t *testing.T) {
	if !New().Offered("/none/installed-updates") {
		t.Error("nobody looked, and the update is said to be not offered")
	}
}

func localPending(t *testing.T, root string) delivery.Intent {
	t.Helper()
	v := began
	f := *v.Folder
	f.Step = delivery.Verifying
	f.Identity = &delivery.Identity{Device: "1", Inode: "2", Birth: "3"}
	v.Folder = &f
	if err := New().Begin(root, v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOfferNewPublishesTheSameRecordAsOffer(t *testing.T) {
	value := delivery.Ready{Handle: "/h", ID: id, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digest, Version: "1.0.0", ArchiveSize: 7}, Notes: "notes"}
	baseline, root := updateRoot(t), updateRoot(t)
	r := New()
	wantDigest, err := r.Offer(baseline, value)
	if err != nil {
		t.Fatal(err)
	}
	gotDigest, err := r.OfferNew(root, value, localPending(t, root))
	if err != nil {
		t.Fatal(err)
	}
	want, got := content(t, baseline, readyFile), content(t, root, readyFile)
	if got != want || gotDigest != wantDigest || gotDigest != digestOf([]byte(got)) {
		t.Fatalf("record or digest differs: %q %q, %q %q", got, want, gotDigest, wantDigest)
	}
}

func TestOfferNewDoesNotOverwriteExistingRecords(t *testing.T) {
	value := delivery.Ready{Handle: "/h", ID: id, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digest, Version: "1.0.0", ArchiveSize: 7}}
	for _, scenario := range []string{"identical", "different", "symlink"} {
		t.Run(scenario, func(t *testing.T) {
			root, r := updateRoot(t), New()
			ready := filepath.Join(root, readyFile)
			if scenario == "identical" {
				if _, err := r.Offer(root, value); err != nil {
					t.Fatal(err)
				}
			} else if scenario == "different" {
				if err := os.WriteFile(ready, []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				foreign := filepath.Join(root, "foreign")
				if err := os.WriteFile(foreign, []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(foreign, ready); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(ready)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := r.OfferNew(root, value, localPending(t, root)); err == nil || got != "" {
				t.Fatalf("existing record accepted: %q %v", got, err)
			}
			after, err := os.ReadFile(ready)
			if err != nil || string(after) != string(before) {
				t.Fatalf("record changed: %q %v", after, err)
			}
			if scenario == "symlink" {
				st, err := os.Lstat(ready)
				if err != nil || st.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("symlink changed: %v", err)
				}
			}
		})
	}
}

func TestOfferNewDoesNotOverwriteARecordPublishedDuringSync(t *testing.T) {
	root, r := updateRoot(t), New()
	value := delivery.Ready{Handle: "/h", ID: id, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digest, Version: "1.0.0", ArchiveSize: 7}}
	syncFile := r.system.sync
	calls := 0
	r.system.sync = func(file *os.File) error {
		calls++
		if err := syncFile(file); err != nil {
			return err
		}
		if calls == 1 {
			return os.WriteFile(filepath.Join(root, readyFile), []byte("foreign"), 0600)
		}
		return nil
	}
	got, err := r.OfferNew(root, value, localPending(t, root))
	if err == nil || got != "" {
		t.Fatalf("accepted concurrent record: %q %v", got, err)
	}
	if calls != 1 {
		t.Fatalf("sync calls: %d, want one", calls)
	}
	if after := content(t, root, readyFile); after != "foreign" {
		t.Fatalf("foreign record changed: %q", after)
	}
}

// A lost directory sync can leave a published record. A fresh reader must
// accept it without relaxing the single-link requirement or retrying the offer.
func TestOfferNewLostSyncLeavesOneReadableName(t *testing.T) {
	root, r := updateRoot(t), New()
	value := delivery.Ready{Handle: "/h", ID: id, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digest, Version: "1.0.0", ArchiveSize: 7}}
	syncFile := r.system.sync
	r.system.sync = func(file *os.File) error {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.IsDir() {
			return os.ErrInvalid
		}
		return syncFile(file)
	}
	if digest, err := r.OfferNew(root, value, localPending(t, root)); err == nil || digest != "" {
		t.Fatal("unconfirmed offer reported success")
	}
	held, _, err := New().Ready(root)
	if err != nil || held == nil || held.Handle != value.Handle {
		t.Fatalf("fresh ready: %+v %v", held, err)
	}
	if names(t, root) != intentFile+" "+readyFile {
		t.Fatalf("extra name after atomic publication: %s", names(t, root))
	}
}

func checkExclusivePublication(t *testing.T) {
	t.Helper()
	root := updateRoot(t)
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	fd := int(directory.Fd())
	for _, name := range []string{"original", "next"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := publishFresh(fd, "original"); err != nil {
		t.Fatal(err)
	}
	if err := publishFresh(fd, "next"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("collision: %v", err)
	}
	if content(t, root, readyFile) != "original" || content(t, root, "next") != "next" {
		t.Fatal("a collision changed the files")
	}
}

func TestOfferNewProtectsPendingDuringSyncAndSettlement(t *testing.T) {
	for _, when := range []string{"sync", "settle", "before move", "at unlink", "confirmed"} {
		t.Run(when, func(t *testing.T) {
			root, r := updateRoot(t), New()
			expected := localPending(t, root)
			value := delivery.Ready{Handle: "/h", ID: id, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digest, Version: "1.0.0", ArchiveSize: 7}}
			other := began
			replace := func() {
				if err := New().Begin(root, other); err != nil {
					t.Fatal(err)
				}
			}
			syncFile := r.system.sync
			r.system.sync = func(file *os.File) error {
				if when == "sync" {
					replace()
				}
				return syncFile(file)
			}
			record, err := r.OfferNew(root, value, expected)
			if when == "sync" {
				if err == nil || record != "" || r.Offered(root) {
					t.Fatal("published despite changed intent")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if when == "settle" {
					replace()
				}
				move, unlink := r.system.exclusive, r.system.unlink
				r.system.exclusive = func(fd int, from, to string) error {
					if when == "before move" && from == intentFile {
						replace()
					}
					return move(fd, from, to)
				}
				r.system.unlink = func(fd int, name string, flags int) error {
					if when == "at unlink" {
						replace()
					}
					return unlink(fd, name, flags)
				}
				owner, err := r.Claim(root)
				if err != nil {
					t.Fatal(err)
				}
				defer owner.Release()
				err = r.SettleNew(root, expected, record, owner)
				if when == "confirmed" {
					if err != nil || names(t, root) != readyFile {
						t.Fatal("not settled", err)
					}
					return
				}
				if err == nil {
					t.Fatal("removed replacement")
				}
			}
			want, _ := encode(intentOf(other))
			if content(t, root, intentFile) != string(want) {
				t.Fatal("changed replacement")
			}
		})
	}
}

func TestSettlementUsesClaimAndOriginalLegacyBytes(t *testing.T) {
	for _, when := range []string{"unchanged", "ready changed", "pending changed", "before open", "during sync"} {
		t.Run(when, func(t *testing.T) {
			root, r := updateRoot(t), New()
			put := func(name, value string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			legacy := `{"archiveSha256":"` + digest + `","buildId":"` + digest + `","schema":"farol.update-download-intent/1"}`
			put(intentFile, legacy)
			put(readyFile, "offer")
			owner, err := r.Claim(root)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Release()
			intent, pending, err := r.PendingRecord(root)
			if err != nil || intent == nil || intent.Folder != nil || pending != digestOf([]byte(legacy)) {
				t.Fatal(intent, pending, err)
			}
			swap := func() {
				if err := os.Rename(root, root+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				put(intentFile, legacy)
				put(readyFile, "offer")
			}
			want, ready := legacy, "offer"
			switch when {
			case "ready changed":
				ready = "other"
				put(readyFile, ready)
			case "pending changed":
				want = legacy + "\n"
				put(intentFile, want)
			case "before open":
				swap()
			case "during sync":
				r.system.sync = func(dir *os.File) error { swap(); return dir.Sync() }
			}
			err = r.SettlePair(root, pending, digestOf([]byte("offer")), owner)
			if when == "unchanged" {
				if err != nil || names(t, root) != readyFile {
					t.Fatal(err, names(t, root))
				}
			} else if err == nil || content(t, root, intentFile) != want || content(t, root, readyFile) != ready {
				t.Fatal("confirmed or changed replacement")
			}
		})
	}
}

func TestOfferNewCannotFollowCopiedPendingIntoReplacementRoot(t *testing.T) {
	root, r := updateRoot(t), New()
	expected := localPending(t, root)
	prior := content(t, root, intentFile)
	owner, err := r.Claim(root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Release()
	r.system.sync = func(file *os.File) error {
		if err := os.Rename(root, root+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, intentFile), []byte(prior), 0600); err != nil {
			t.Fatal(err)
		}
		return file.Sync()
	}
	value := delivery.Ready{Handle: "/h", ID: id, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digest, Version: "1.0.0", ArchiveSize: 7}}
	if record, err := r.ForOwner(owner).OfferNew(root, value, expected); err == nil || record != "" || names(t, root) != intentFile || names(t, root+".old") != intentFile || content(t, root, intentFile) != prior {
		t.Fatal("published after replacement", record, err)
	}
}
