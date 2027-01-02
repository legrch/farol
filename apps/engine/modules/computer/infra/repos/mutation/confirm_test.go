//go:build darwin || linux

package mutation

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A record is read a second time only where it had changed just before the first
// read, since a coarse file clock could stamp another change with the same times.
func TestStreamRecheckReadsAgainWhatItsTimesCannotShow(t *testing.T) {
	for name, rewrite := range map[string]bool{
		"unchanged":                 false,
		"rewritten within one tick": true,
	} {
		t.Run(name, func(t *testing.T) {
			o, root, entries, _ := streamFixture(t, 30)
			time.Sleep(2 * stampMargin)
			fresh := filepath.Join(root.Path, "mutations", entries[3].key)
			write(t, fresh, entries[3].raw, 0600)
			// Stamped ahead, it stays recent however slowly the read comes.
			ahead := time.Now().Add(time.Hour)
			if err := os.Chtimes(fresh, ahead, ahead); err != nil {
				t.Fatal(err)
			}
			stamps, err := o.stream(func(string, []byte) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			for key, stamp := range stamps {
				if (stamp.sum != nil) != (key == entries[3].key) {
					t.Fatalf("record %s: digest kept is %t", key, stamp.sum != nil)
				}
			}
			if rewrite {
				raw := append([]byte(nil), entries[3].raw...)
				raw[len(raw)/2] ^= 0x01
				write(t, fresh, raw, 0600)
				// What a tick that covers both writes would leave.
				var now unix.Stat_t
				if err := unix.Lstat(fresh, &now); err != nil {
					t.Fatal(err)
				}
				stamp := stamps[entries[3].key]
				stamp.mtime, stamp.ctime = now.Mtim, now.Ctim
				stamps[entries[3].key] = stamp
			}
			var mu sync.Mutex
			var opened []string
			o.d.opened = func(key string) {
				mu.Lock()
				defer mu.Unlock()
				opened = append(opened, key)
			}
			if err := o.confirm(stamps); (err != nil) != rewrite {
				t.Fatal(err)
			}
			if !slices.Equal(opened, []string{entries[3].key}) {
				t.Fatal("opened", opened)
			}
		})
	}
}

// A time in the future is no older than any read.
func TestStampKeepsTheDigestOfARecordStampedAhead(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		age  time.Duration
		kept bool
	}{
		"old":          {age: time.Second},
		"just written": {kept: true},
		"ahead":        {age: -time.Hour, kept: true},
	} {
		at, err := unix.TimeToTimespec(now.Add(-c.age))
		if err != nil {
			t.Fatal(err)
		}
		if got := stampRead(unix.Stat_t{
			Mtim: at,
			Ctim: at,
		}, []byte("x"), now).sum != nil; got != c.kept {
			t.Fatal(name, got)
		}
	}
}

func TestStreamRecheckRefusesEveryKindOfChange(t *testing.T) {
	changes := map[string]func(t *testing.T, mutations string, entries []settledBytes){
		"same-bytes-new-inode": func(t *testing.T, mutations string, entries []settledBytes) {
			replacement := filepath.Join(mutations, "..", "replacement")
			write(t, replacement, entries[3].raw, 0600)
			if err := os.Rename(replacement, filepath.Join(mutations, entries[3].key)); err != nil {
				t.Fatal(err)
			}
		},
		"changed-bytes-same-size": func(t *testing.T, mutations string, entries []settledBytes) {
			raw := append([]byte(nil), entries[3].raw...)
			raw[len(raw)/2] ^= 0x01
			write(t, filepath.Join(mutations, entries[3].key), raw, 0600)
		},
		"touched": func(t *testing.T, mutations string, entries []settledBytes) {
			now := time.Now().Add(time.Hour)
			if err := os.Chtimes(filepath.Join(mutations, entries[3].key), now, now); err != nil {
				t.Fatal(err)
			}
		},
		"removed": func(t *testing.T, mutations string, entries []settledBytes) {
			if err := os.Remove(filepath.Join(mutations, entries[3].key)); err != nil {
				t.Fatal(err)
			}
		},
		"added": func(t *testing.T, mutations string, entries []settledBytes) {
			write(t, filepath.Join(mutations, strings.Repeat("0", 64)+".json"), entries[3].raw, 0600)
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			o, root, entries, _ := streamFixture(t, 30)
			stamps, err := o.stream(func(string, []byte) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			change(t, filepath.Join(root.Path, "mutations"), entries)
			after := settledNativeSnapshot(t, root.Path)
			if err := o.confirm(stamps); err == nil {
				t.Fatal("a changed store passed the recheck")
			}
			settledNativePreserved(t, root.Path, after)
		})
	}
}

// The last listing and stat of every name is what catches a record that changed
// after it was read.
func TestStreamConfirmCatchesAnInPlaceChange(t *testing.T) {
	o, root, entries, _ := streamFixture(t, 30)
	stamps, err := o.stream(func(string, []byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root.Path, "mutations", entries[5].key), append(entries[5].raw[:len(entries[5].raw):len(entries[5].raw)], '\n'), 0600)
	if err := o.confirm(stamps); err == nil {
		t.Fatal("in-place change after the record was read passed")
	}
}
