//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLoadGoldenRows(t *testing.T) {
	for _, row := range rows(t).Loads {
		t.Run(row.Name, func(t *testing.T) {
			r := opened(t)
			if err := os.MkdirAll(records(r), 0o700); err != nil {
				t.Fatal(err)
			}
			target, other := filepath.Join(records(r), name), filepath.Join(records(r), "other.json")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch row.Kind {
			case "directory":
				must(os.Mkdir(target, 0o700))
			case "link":
				must(os.WriteFile(other, []byte(row.Text), 0o600))
				must(os.Symlink(other, target))
			case "hardlink":
				must(os.WriteFile(other, []byte(row.Text), 0o600))
				must(os.Link(other, target))
			case "":
				must(os.WriteFile(target, []byte(row.Text), 0o600))
				if row.Mode != "" {
					mode, err := strconv.ParseUint(row.Mode, 8, 32)
					must(err)
					must(os.Chmod(target, os.FileMode(mode)))
				}
			default:
				t.Fatal("unknown kind", row.Kind)
			}
			record, err := r.FindSavedConversation(context.Background())
			if row.Code != nil {
				if record != nil || err == nil || err.Error() != *row.Code {
					t.Fatalf("got %+v, %v; want %s", record, err, *row.Code)
				}
			} else {
				if err != nil || record == nil || row.Record == nil {
					t.Fatalf("got %+v, %v", record, err)
				}
				want := row.Record
				address := ""
				if want.ConversationURL != nil {
					address = *want.ConversationURL
				}
				if string(record.State) != want.State || record.OperationID != want.OperationID ||
					record.Address != address || record.UpdatedAt != *want.UpdatedAt {
					t.Fatalf("got %+v; want %+v", *record, *want)
				}
			}
			// Reading changes nothing, whatever it found.
			if row.Kind == "" && row.Mode == "" && content(t, r) != row.Text {
				t.Fatal("the file changed")
			}
		})
	}
}

// Nothing waits for the writer of a pipe.
func TestLoadRefusesAPipe(t *testing.T) {
	r := opened(t)
	if err := os.MkdirAll(records(r), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(records(r), name), 0o600); err != nil {
		t.Fatal(err)
	}
	if record, err := r.FindSavedConversation(context.Background()); record != nil || !errors.Is(err, errUnsafe) {
		t.Fatal(record, err)
	}
}

func TestLoadCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := opened(t)
	if record, err := r.FindSavedConversation(ctx); record != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(record, err)
	}
	if _, err := os.Lstat(r.state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a cancelled load created the directory", err)
	}
}
