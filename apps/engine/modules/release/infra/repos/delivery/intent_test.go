//go:build darwin || linux

package delivery

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func TestADownloadIsRecordedAsTheDesktopReadsIt(t *testing.T) {
	root, r := updateRoot(t), New()
	if pending, err := r.Pending(root); pending != nil || err != nil {
		t.Fatal(pending, err)
	}
	intent := began
	folder := *began.Folder
	intent.Folder = &folder
	text := `{"schema":"farol.update-download-intent/1","buildId":"` + digest + `","archiveSha256":"` + digest +
		`","download":{"phase":"downloading","id":"` + id + `","producer":{"pid":42,"processStart":"Fri Nov 20 10:00:00 2026"}`
	for _, step := range []struct {
		identity *delivery.Identity
		want     string
	}{
		{nil, text + "}}\n"},
		{&delivery.Identity{Device: "1", Inode: "2", Birth: "3"}, text + `,"identity":{"dev":"1","ino":"2","birthtimeNs":"3"}}}` + "\n"},
	} {
		folder.Identity = step.identity
		if err := r.Begin(root, intent); err != nil {
			t.Fatal(err)
		}
		if got := content(t, root, intentFile); got != step.want {
			t.Errorf("record = %s", got)
		}
		at := time.Date(2026, time.November, 20, 10, 0, 0, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(root, intentFile), at, at); err != nil {
			t.Fatal(err)
		}
		want := intent
		want.Written = at.UnixMilli()
		if got, err := r.Pending(root); err != nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("read back %+v, %v", got, err)
		}
	}
	if err := r.Interrupt(root, intent, 1_796_000_000_123); err != nil {
		t.Fatal(err)
	}
	want := `{"schema":"farol.interrupted-download/1","intent":` + strings.TrimSuffix(content(t, root, intentFile), "\n") +
		`,"outcome":"producer-ended-stage-removed","observedAt":"2026-11-30T00:53:20.123Z"}` + "\n"
	if got := content(t, root, interruptedFile); got != want {
		t.Errorf("record = %s, want %s", got, want)
	}
	if err := r.Settle(root); err != nil || names(t, root) != interruptedFile {
		t.Error(names(t, root), err)
	}
	if r.Settle(root) == nil {
		t.Error("a record that is not there was settled")
	}
}

func TestAnUnreadableIntentIsNotWrittenOrTrusted(t *testing.T) {
	root, r := updateRoot(t), New()
	if r.Begin(root, delivery.Intent{BuildID: "short", ArchiveSHA256: digest}) == nil || names(t, root) != "" {
		t.Error("a record that no reader takes was written")
	}
	if err := os.WriteFile(filepath.Join(root, intentFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pending, err := r.Pending(root); pending != nil || err == nil {
		t.Error("a damaged record is no record", pending, err)
	}
}

func TestAnOldIntentNamesNoFolder(t *testing.T) {
	root := updateRoot(t)
	if err := os.WriteFile(filepath.Join(root, intentFile), []byte(`{"schema":"farol.update-download-intent/1","buildId":"`+digest+`","archiveSha256":"`+digest+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := New().Pending(root); err != nil || got == nil || got.Folder != nil {
		t.Error(got, err)
	}
}

func TestAStandingFenceStaysAsItIs(t *testing.T) {
	root, r := updateRoot(t), New()
	if err := r.Fence(root, "/one"); err != nil {
		t.Fatal(err)
	}
	if err := r.Fence(root, "/two"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, root, fenceFile); got != `{"schema":"farol.update-package-cleanup/1","handle":"/one"}`+"\n" {
		t.Error(got)
	}
}
