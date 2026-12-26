//go:build darwin || linux

package delivery

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"os"
	"path/filepath"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func TestRetireLocal(t *testing.T) {
	const archive = "3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip"
	for _, scenario := range []string{"empty", "empty archive", "swapped folder", "foreign extraction", "nonempty archive", "bad digest", "wrong producer", "swap before move", "swap before unlink", "replace intent"} {
		t.Run(scenario, func(t *testing.T) {
			root, disk := updateRoot(t), New()
			name := "download-" + id
			directory := filepath.Join(root, name)
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			found, err := disk.Look(root, name)
			if err != nil || found == nil {
				t.Fatalf("witness: %+v %v", found, err)
			}
			producer := int64(os.Getppid())
			if scenario == "wrong producer" {
				producer++
			}
			intent := release.Intent{BuildID: digest, ArchiveSHA256: digest, Folder: &release.Folder{Step: release.Downloading, ID: id, Producer: release.Producer{PID: producer, Start: "Fri Nov 20 10:00:00 2026"}, Identity: &found.Identity}}
			if err := disk.Begin(root, intent); err != nil {
				t.Fatal(err)
			}
			pending, err := os.ReadFile(filepath.Join(root, intentFile))
			if err != nil {
				t.Fatal(err)
			}
			witness := digestOf(pending)
			if scenario == "bad digest" {
				witness = strings.Repeat("0", 64)
			}
			if scenario == "empty archive" || scenario == "nonempty archive" || strings.HasPrefix(scenario, "swap before") {
				sub := filepath.Join(directory, "github-updates")
				if err := os.Mkdir(sub, 0700); err != nil {
					t.Fatal(err)
				}
				var data []byte
				if scenario == "nonempty archive" {
					data = []byte("foreign")
				}
				if err := os.WriteFile(filepath.Join(sub, archive), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "foreign extraction" {
				sub := filepath.Join(directory, "farol-update-verify-Ab1234")
				if err := os.Mkdir(sub, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(sub, "sentinel"), []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			parent, err := os.Open(directory)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			if scenario == "swapped folder" {
				if err := os.Rename(directory, directory+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(directory, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(directory, "sentinel"), []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(directory, "github-updates", archive)
			swap := func() {
				if err := os.Rename(file, file+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "swap before move" {
				original := disk.system.exclusive
				disk.system.exclusive = func(fd int, from, to string) error {
					if from == archive {
						swap()
					}
					return original(fd, from, to)
				}
			}
			if scenario == "swap before unlink" {
				original := disk.system.unlink
				disk.system.unlink = func(fd int, entry string, flags int) error {
					if strings.HasPrefix(entry, ".retiring-") {
						if err := os.WriteFile(file, []byte("foreign"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					return original(fd, entry, flags)
				}
			}
			if scenario == "replace intent" {
				original := disk.system.sync
				disk.system.sync = func(dir *os.File) error {
					if _, err := os.Lstat(directory); errors.Is(err, os.ErrNotExist) {
						pending = []byte("foreign")
						if err := os.WriteFile(filepath.Join(root, intentFile), pending, 0600); err != nil {
							t.Fatal(err)
						}
					}
					return original(dir)
				}
			}
			err = disk.retireLocal(context.Background(), root, parent, name, witness, os.Getppid())
			success := scenario == "empty" || scenario == "empty archive"
			if success {
				if err != nil {
					t.Fatalf("retire: %v", err)
				}
				if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("directory remains: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("unproved retirement accepted")
				}
				if _, err := os.Stat(directory); err != nil && scenario != "replace intent" {
					t.Fatalf("directory lost: %v", err)
				}
				switch scenario {
				case "swapped folder":
					if got, err := os.ReadFile(filepath.Join(directory, "sentinel")); err != nil || string(got) != "foreign" {
						t.Fatalf("foreign file: %q %v", got, err)
					}
					if _, err := os.Stat(directory + ".old"); err != nil {
						t.Fatalf("original directory lost: %v", err)
					}
				case "foreign extraction":
					if got, err := os.ReadFile(filepath.Join(directory, "farol-update-verify-Ab1234", "sentinel")); err != nil || string(got) != "foreign" {
						t.Fatalf("extraction: %q %v", got, err)
					}
				case "nonempty archive", "swap before move", "swap before unlink":
					if got, err := os.ReadFile(filepath.Join(directory, "github-updates", archive)); err != nil || string(got) != "foreign" {
						t.Fatalf("archive: %q %v", got, err)
					}
				}
			}
			after, err := os.ReadFile(filepath.Join(root, intentFile))
			if success && errors.Is(err, os.ErrNotExist) {
				return
			}
			if success || err != nil || string(after) != string(pending) {
				t.Fatalf("pending changed: %q %v", after, err)
			}
		})
	}
}

func TestSettleLocalRequiresBothOriginalRecords(t *testing.T) {
	for _, scenario := range []string{"unchanged", "pending", "ready", "producer", "phase", "missing archive", "changed archive"} {
		t.Run(scenario, func(t *testing.T) {
			root, r := updateRoot(t), New()
			name := "download-" + id
			folder := filepath.Join(root, name)
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			found, err := r.Look(root, name)
			if err != nil || found == nil {
				t.Fatal(err)
			}
			parent, err := os.Open(folder)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			producer := int64(os.Getppid())
			if scenario == "producer" {
				producer++
			}
			intent := release.Intent{BuildID: digest, ArchiveSHA256: digestOf([]byte("archive")), Folder: &release.Folder{Step: release.Verifying, ID: id, Producer: release.Producer{PID: producer, Start: "Fri Nov 20 10:00:00 2026"}, Identity: &found.Identity}}
			if scenario == "phase" {
				intent.Folder.Step = release.Downloading
			}
			if err := r.Begin(root, intent); err != nil {
				t.Fatal(err)
			}
			expected := digestOf([]byte(content(t, root, intentFile)))
			handle := filepath.Join(folder, "github-updates", "3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip")
			if err := os.Mkdir(filepath.Dir(handle), 0700); err != nil {
				t.Fatal(err)
			}
			if scenario != "missing archive" {
				data := []byte("archive")
				if scenario == "changed archive" {
					data = []byte("foreign")
				}
				if err := os.WriteFile(handle, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			record, err := r.Offer(root, release.Ready{ID: id, Handle: handle, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digestOf([]byte("archive")), ArchiveSize: 7}})
			if err != nil {
				t.Fatal(err)
			}
			for label, file := range map[string]string{"ready": readyFile, "pending": intentFile} {
				if scenario == label {
					if err := os.WriteFile(filepath.Join(root, file), []byte(content(t, root, file)+" "), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			pending, before := content(t, root, intentFile), content(t, root, readyFile)
			err = r.finishLocal(t.Context(), root, parent, name, expected, os.Getppid(), record)
			if scenario == "unchanged" {
				if err != nil || !r.absent(root, intentFile) {
					t.Fatal("not settled", err)
				}
			} else if err == nil || content(t, root, intentFile) != pending {
				t.Fatal("accepted different intent")
			}
			if content(t, root, readyFile) != before {
				t.Fatal("ready changed")
			}
			if _, err := os.Stat(folder); err != nil {
				t.Fatal(err)
			}
		})
	}
}
