//go:build darwin || linux

package delivery

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func TestRetireInterrupted(t *testing.T) {
	for _, scenario := range []string{"success", "trailing receipt", "duplicate key", "pending swapped", "receipt swapped", "new pending", "stage present", "displaced present", "ready present"} {
		t.Run(scenario, func(t *testing.T) {
			root, r := updateRoot(t), New()
			value := domain.Intent{BuildID: digest, ArchiveSHA256: digest, Folder: &domain.Folder{Step: domain.Downloading, ID: id, Producer: domain.Producer{PID: int64(os.Getppid()), Start: "Fri Nov 20 10:00:00 2026"}}}
			if err := r.Begin(root, value); err != nil {
				t.Fatal(err)
			}
			if err := r.Interrupt(root, value, 1796000000123); err != nil {
				t.Fatal(err)
			}
			pending := content(t, root, intentFile)
			receipt := content(t, root, interruptedFile)
			parent, err := os.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			switch scenario {
			case "trailing receipt", "duplicate key":
				if scenario == "trailing receipt" {
					receipt += "{}"
				} else {
					receipt = "{\"schema\":null," + receipt[1:]
				}
				if err := os.WriteFile(filepath.Join(root, interruptedFile), []byte(receipt), 0600); err != nil {
					t.Fatal(err)
				}
			case "stage present", "displaced present":
				name := domain.FolderPrefix + id
				if scenario == "displaced present" {
					name += domain.RemovingSuffix
				}
				if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
					t.Fatal(err)
				}
			case "ready present":
				if err := os.WriteFile(filepath.Join(root, readyFile), []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			original := r.system.exclusive
			r.system.exclusive = func(fd int, from, to string) error {
				switch scenario {
				case "pending swapped":
					if err := os.Remove(filepath.Join(root, intentFile)); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(root, intentFile), []byte("foreign"), 0600); err != nil {
						t.Fatal(err)
					}
				case "receipt swapped":
					if err := os.WriteFile(filepath.Join(root, interruptedFile), []byte("foreign"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				err := original(fd, from, to)
				if scenario == "new pending" && err == nil {
					if e := os.WriteFile(filepath.Join(root, intentFile), []byte("foreign"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				return err
			}
			err = r.retireInterrupted(context.Background(), root, parent, digestOf([]byte(pending)), digestOf([]byte(receipt)))
			if scenario == "success" {
				if err != nil || !r.absent(root, intentFile) || !r.absent(root, retiringInterrupted) || content(t, root, interruptedFile) != receipt {
					t.Fatalf("success: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted uncertain retirement")
			}
			if !r.absent(root, retiringInterrupted) {
				fresh := settleMachine{folder: settleFolder{root: root}, runs: "source"}
				want := "UPDATE_RECOVERY_UNAVAILABLE"
				if scenario == "receipt swapped" {
					// The intent is back, and its producer still lives.
					want = "UPDATE_STAGING_OUTCOME_UNKNOWN"
				}
				if got, _ := fresh.start(t, New()); got != want {
					t.Fatal(got)
				}
			}
			switch scenario {
			case "pending swapped":
				if content(t, root, retiringInterrupted) != "foreign" {
					t.Fatal("replacement lost")
				}
			case "receipt swapped":
				if content(t, root, interruptedFile) != "foreign" || content(t, root, intentFile) != pending || !r.absent(root, retiringInterrupted) {
					t.Fatal("evidence lost")
				}
			case "new pending":
				if content(t, root, intentFile) != "foreign" || content(t, root, retiringInterrupted) != pending {
					t.Fatal("evidence lost")
				}
			default:
				if content(t, root, intentFile) != pending {
					t.Fatal("pending lost")
				}
			}
		})
	}
}
