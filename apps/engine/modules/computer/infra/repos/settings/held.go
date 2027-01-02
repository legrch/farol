package settings

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/pkg/durable"
)

const (
	heldName = "resume-held"
	// heldVersion is the format:
	// {"version":1,"unknown":false,"reductions":[{"before":{...},"lowered":{...}}]},
	// each entry the settings document a change of the owner was asked over, and
	// that document as he lowered it.
	heldVersion = 1.0
	heldMaximum = 8 * maximum
)

// Mark is the held-access mark of one state folder.
type Mark struct {
	beside *Repo
}

var _ repoport.HeldMark = Mark{}

// Held is the mark beside this document. Fence does not close it: a writer that
// is lost still says what it could not save.
func (f *Repo) Held() Mark {
	return Mark{f}
}

func (m Mark) path() string {
	return filepath.Join(m.beside.root, heldName)
}

// ReadHeld answers nothing held only where there is no mark, or one that says so.
func (m Mark) ReadHeld() reduction.HeldAccess {
	unknown := reduction.HeldAccess{Unknown: true}
	file, err := os.OpenFile(m.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return reduction.HeldAccess{}
	case err != nil:
		return unknown
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !private(info) {
		return unknown
	}
	raw, err := io.ReadAll(io.LimitReader(file, heldMaximum+1))
	if err != nil || len(raw) > heldMaximum {
		return unknown
	}
	held, err := heldFrom(raw)
	if err != nil {
		return unknown
	}
	return held
}

// heldFrom reads exactly what heldText writes.
func heldFrom(raw []byte) (reduction.HeldAccess, error) {
	value, err := document.Decode(raw)
	if err != nil {
		return reduction.HeldAccess{}, err
	}
	mark, _ := value.(*document.Object)
	entries, listed := mark.Get("reductions").([]any)
	unknown, said := mark.Get("unknown").(bool)
	if mark.Get("version") != heldVersion || !listed || !said || len(mark.Keys()) != 3 {
		return reduction.HeldAccess{}, domain.ErrSettingsCorrupt
	}
	held := reduction.HeldAccess{Unknown: unknown}
	for _, entry := range entries {
		pair, _ := entry.(*document.Object)
		before, err := document.Parse(pair.Get("before"))
		if err != nil {
			return reduction.HeldAccess{}, err
		}
		lowered, err := document.Parse(pair.Get("lowered"))
		if err != nil {
			return reduction.HeldAccess{}, err
		}
		if len(pair.Keys()) != 2 {
			return reduction.HeldAccess{}, domain.ErrSettingsCorrupt
		}
		held.Reductions = append(held.Reductions, reduction.Reduction{
			Before:  before,
			Lowered: lowered,
		})
	}
	return held, nil
}

func heldText(held reduction.HeldAccess) []byte {
	entries := make([]any, 0, len(held.Reductions))
	for _, one := range held.Reductions {
		entries = append(entries, document.New(document.Pair{
			Key:   "before",
			Value: one.Before,
		}, document.Pair{
			Key:   "lowered",
			Value: one.Lowered,
		}))
	}
	return append(document.Compact(document.New(document.Pair{
		Key:   "version",
		Value: heldVersion,
	},
		document.Pair{
			Key:   "unknown",
			Value: held.Unknown,
		}, document.Pair{
			Key:   "reductions",
			Value: entries,
		})), '\n')
}

// SaveHeld replaces the mark through a synced sibling. What does not fit, or would
// not be read back, is written as unknown.
func (m Mark) SaveHeld(held reduction.HeldAccess) error {
	raw := heldText(held)
	if _, err := heldFrom(raw); err != nil || len(raw) > heldMaximum {
		raw = heldText(reduction.HeldAccess{Unknown: true})
	}
	if err := m.beside.prepare(); err != nil {
		return err
	}
	temporary, err := m.beside.stage(heldName, raw)
	if err != nil {
		return err
	}
	if err := os.Rename(temporary, m.path()); err != nil {
		return errors.Join(err, os.Remove(temporary))
	}
	return durable.Directory(m.beside.root)
}

// DeleteHeld is durable once it answers no error: a removal that was not synced is
// synced by the next one.
func (m Mark) DeleteHeld() error {
	if err := os.Remove(m.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return durable.Directory(m.beside.root)
}
