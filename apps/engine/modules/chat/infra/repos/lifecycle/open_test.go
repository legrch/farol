//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

type knownRetirement struct {
	receipt journal.RetirementReceipt
}

func (k knownRetirement) WithRetirement(_ context.Context, inspect func(*journal.RetirementReceipt) error) error {
	r := k.receipt
	return inspect(&r)
}

func TestOpeningKeepsOnlyTheWriterItOpened(t *testing.T) {
	ctx := context.Background()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	root := Root{
		Path:      path,
		ProfileID: "profile",
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
		OwnerUID:  st.Uid,
	}
	limits := Limits{
		Bytes:   1048576,
		Records: 4096,
	}

	refused := &Opening{
		Root:   root,
		Limits: limits,
	}
	if err := refused.SucceedJournal(ctx, repoport.SucceedJournalParams{
		Next: journal.Scope{
			ProfileID:         "profile",
			BackendGeneration: "two",
		},
		Origin: nil,
	}); !errors.Is(err, Invalid) || refused.Journal != nil {
		t.Fatal("succeeded without proof", err)
	}

	first := &Opening{
		Root:   root,
		Limits: limits,
	}
	if err := first.CreateJournal(ctx); err != nil || first.Journal == nil {
		t.Fatal("create", err)
	}
	scope := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "one",
	}
	if _, err := first.Journal.OpenJournal(ctx, scope); err != nil {
		t.Fatal(err)
	}
	receipt, err := first.Journal.RetireJournal(ctx, journal.RetirementWrite{
		Scope:    scope,
		Root:     root.identity(),
		Revision: 1,
		Turns:    []journal.RetirementTurn{},
	})
	if err != nil {
		t.Fatal(err)
	}

	second := &Opening{
		Root:   root,
		Limits: limits,
	}
	if err := second.CreateJournal(ctx); err == nil || second.Journal != nil {
		t.Fatal("created over a claimed journal", err)
	}
	next := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "two",
	}
	if err := second.SucceedJournal(ctx, repoport.SucceedJournalParams{
		Next:   next,
		Origin: knownRetirement{*receipt},
	}); err != nil || second.Journal == nil {
		t.Fatal("succeed", err)
	}
	head, err := second.Journal.OpenJournal(ctx, next)
	if err != nil || head.Scope != next || head.Revision != 0 {
		t.Fatal("successor scope", head, err)
	}
	if err := second.Journal.Close(); err != nil {
		t.Fatal(err)
	}
}
